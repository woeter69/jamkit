#if canImport(AVFAudio)
    import AVFAudio
    import Darwin
    import Foundation
    import JamkitCore
    import XCTest

    @testable import JamkitAudio

    private final class AudioTestClock: @unchecked Sendable {
        private let lock = NSLock()
        private var instant: Int64 = 1_000_000_000
        func now() -> Int64 {
            lock.lock()
            defer { lock.unlock() }
            return instant
        }
        func set(_ instant: Int64) {
            lock.lock()
            self.instant = instant
            lock.unlock()
        }
    }
    private final class AudioSynthesisTracker: @unchecked Sendable {
        private let lock = NSLock()
        private var active = 0
        private var count = 0
        private var maximum = 0
        func current() -> (Int, Int, Int) {
            lock.lock()
            defer { lock.unlock() }
            return (active, count, maximum)
        }
        func render(_ track: DemoTrack) throws -> DemoPCM {
            lock.lock()
            count += 1
            let number = count
            active += 1
            maximum = max(maximum, active)
            lock.unlock()
            defer {
                lock.lock()
                active -= 1
                lock.unlock()
            }
            if number == 1 {
                let deadline = ContinuousClock.now.advanced(by: .seconds(2))
                while ContinuousClock.now < deadline {
                    try Task.checkCancellation()
                    Thread.sleep(forTimeInterval: 0.001)
                }
                throw AppleDemoAudioError.engine
            }
            return try DemoPCM.render(track)
        }
    }
    @MainActor
    private final class AudioTestDriver: DemoAudioDriver {
        var loaded: DemoPCM?
        var starts: [(Int64, Int64)] = []
        var value = DemoAudioObservation()
        var failsLoad = false
        var failsStart = false
        func load(_ pcm: DemoPCM) throws {
            if failsLoad { throw AppleDemoAudioError.engine }
            loaded = pcm
        }
        func start(deadline: Int64, frame: Int64, checkedNow: Int64) throws -> Int64 {
            if failsStart { throw AppleDemoAudioError.engine }
            starts.append((deadline, frame))
            value = DemoAudioObservation(running: true, frame: frame, hostTime: mach_absolute_time())
            return frame
        }
        func observation() -> DemoAudioObservation { value }
        func stop() { value = DemoAudioObservation() }
        func close() {
            stop()
            loaded = nil
        }
    }

    @MainActor
    private func waitForAudio(_ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now.advanced(by: .seconds(3))
        while ContinuousClock.now < deadline {
            if condition() { return }
            try await Task.sleep(for: .milliseconds(1))
        }
        XCTFail("Audio condition not reached")
        throw AppleDemoAudioError.engine
    }

    @MainActor
    final class AppleDemoAudioProviderTests: XCTestCase {
        private func make(_ driver: AudioTestDriver, clock: AudioTestClock) -> AppleDemoAudioProvider {
            let provider = AppleDemoAudioProvider(driver: driver, nowNanos: { clock.now() })
            addTeardownBlock { await provider.close() }
            return provider
        }
        func testPreparationIsSilentAndResolvesOnlyOriginalDemoTracks() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let provider = make(driver, clock: clock)
            try await provider.prepare("demo:copper-lines")
            XCTAssertEqual(provider.state.status, .ready)
            XCTAssertEqual(driver.loaded?.samples.count, 661_500)
            XCTAssertTrue(driver.starts.isEmpty)
            XCTAssertEqual(provider.search("BLUE").first?.id, "demo:blue-hour")
            XCTAssertThrowsError(try provider.resolve("apple-music:any"))
        }
        func testFutureStartPauseAndStaleCompletionCannotRestartOutput() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let provider = make(driver, clock: clock)
            try await provider.prepare("demo:copper-lines")
            try provider.playAt(elapsedNanos: 1_500_000_000, positionMillis: 1000)
            XCTAssertEqual(provider.state.status, .ready)
            XCTAssertEqual(driver.starts.last?.1, 22_050)
            provider.pause()
            driver.value.ended = true
            clock.set(2_000_000_000)
            XCTAssertEqual(provider.state.status, .paused)
            XCTAssertEqual(driver.starts.count, 1)
            try provider.playAt(elapsedNanos: clock.now(), positionMillis: 1000)
            XCTAssertEqual(provider.state.status, .playing)
        }
        func testSeekPreservesPausedOrPlayingIntentAndEndPosition() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let provider = make(driver, clock: clock)
            try await provider.prepare("demo:copper-lines")
            try provider.seek(positionMillis: 1200)
            XCTAssertEqual(provider.state.status, .paused)
            XCTAssertTrue(driver.starts.isEmpty)
            try provider.playAt(elapsedNanos: clock.now(), positionMillis: 1200)
            try provider.seek(positionMillis: 5000)
            XCTAssertEqual(driver.starts.count, 2)
            XCTAssertEqual(driver.starts.last?.1, 110_250)
            provider.pause()
            try provider.seek(positionMillis: 30_000)
            XCTAssertEqual(provider.state.status, .ended)
            XCTAssertEqual(provider.state.positionMillis, 30_000)
        }
        func testConcurrentPreparationsCancelAndJoinWithoutBlockingTheMainActor() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let tracker = AudioSynthesisTracker()
            let provider = AppleDemoAudioProvider(
                driver: driver, nowNanos: { clock.now() }, synthesize: { try tracker.render($0) })
            addTeardownBlock { await provider.close() }
            let old = Task { try await provider.prepare("demo:copper-lines") }
            try await waitForAudio { tracker.current().0 == 1 }
            try await provider.prepare("demo:blue-hour")
            do {
                try await old.value
                XCTFail("Superseded preparation succeeded")
            } catch is CancellationError {}
            XCTAssertEqual(tracker.current().0, 0)
            XCTAssertEqual(tracker.current().2, 1)
            XCTAssertEqual(provider.state.track?.id, "demo:blue-hour")
            XCTAssertEqual(provider.state.status, .ready)
        }
        func testCloseJoinsPreparationAndRejectsFurtherUse() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let tracker = AudioSynthesisTracker()
            let provider = AppleDemoAudioProvider(
                driver: driver, nowNanos: { clock.now() }, synthesize: { try tracker.render($0) })
            let preparation = Task { try await provider.prepare("demo:copper-lines") }
            try await waitForAudio { tracker.current().0 == 1 }
            await provider.close()
            _ = try? await preparation.value
            XCTAssertEqual(tracker.current().0, 0)
            XCTAssertNil(driver.loaded)
            XCTAssertEqual(provider.state.status, .idle)
            XCTAssertThrowsError(try provider.playAt(elapsedNanos: clock.now(), positionMillis: 0))
            do {
                try await provider.prepare("demo:copper-lines")
                XCTFail("Closed provider prepared")
            } catch { XCTAssertEqual(error as? AppleDemoAudioError, .closed) }
        }
        func testAlreadyCanceledPreparationLeavesNoPendingState() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let provider = make(driver, clock: clock)
            let preparation = Task { try await provider.prepare("demo:copper-lines") }
            preparation.cancel()
            do {
                try await preparation.value
                XCTFail("Canceled preparation succeeded")
            } catch is CancellationError {}
            XCTAssertEqual(provider.state.status, .idle)
            XCTAssertNil(driver.loaded)
        }
        func testEngineFailuresAndInvalidCommandsCannotArmOutput() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let provider = make(driver, clock: clock)
            XCTAssertThrowsError(try provider.playAt(elapsedNanos: clock.now(), positionMillis: 0))
            driver.failsLoad = true
            do {
                try await provider.prepare("demo:copper-lines")
                XCTFail("Failed load accepted")
            } catch {}
            XCTAssertEqual(provider.state.status, .failed)
            driver.failsLoad = false
            try await provider.prepare("demo:copper-lines")
            XCTAssertThrowsError(try provider.playAt(elapsedNanos: clock.now(), positionMillis: -1))
            XCTAssertThrowsError(try provider.playAt(elapsedNanos: clock.now() + 31_000_000_000, positionMillis: 0))
            XCTAssertEqual(provider.lastFailure, .timing)
            XCTAssertTrue(driver.starts.isEmpty)
            driver.failsStart = true
            XCTAssertThrowsError(try provider.playAt(elapsedNanos: clock.now(), positionMillis: 0))
            XCTAssertEqual(provider.lastFailure, .engine)
        }
        func testObservationsUseRenderHostTimeAndRejectFutureOrStaleFrames() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let host = AVAudioTime.hostTime(forSeconds: 10)
            let provider = AppleDemoAudioProvider(driver: driver, nowNanos: { clock.now() }, hostNow: { host })
            addTeardownBlock { await provider.close() }
            try await provider.prepare("demo:copper-lines")
            try provider.playAt(elapsedNanos: clock.now(), positionMillis: 0)
            driver.value.hostTime = host - AVAudioTime.hostTime(forSeconds: 0.1)
            let observed = try XCTUnwrap(provider.state.observedElapsedNanos)
            XCTAssertLessThanOrEqual(abs(observed - 900_000_000), 2)
            driver.value.hostTime = host + 1
            XCTAssertNil(provider.state.observedElapsedNanos)
            driver.value.hostTime = host - AVAudioTime.hostTime(forSeconds: 0.6)
            XCTAssertNil(provider.state.observedElapsedNanos)
        }
        func testDivergenceBetweenElapsedAndAudioHostClocksCancelsOutput() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let hostClock = AudioTestClock()
            let provider = AppleDemoAudioProvider(
                driver: driver, nowNanos: { clock.now() },
                hostNow: { AVAudioTime.hostTime(forSeconds: Double(hostClock.now()) / 1_000_000_000) })
            addTeardownBlock { await provider.close() }
            try await provider.prepare("demo:copper-lines")
            try provider.playAt(elapsedNanos: clock.now(), positionMillis: 0)
            clock.set(2_000_000_000)  // Simulated sleep included by ContinuousClock but absent from host time.
            XCTAssertEqual(provider.state.status, .failed)
            XCTAssertEqual(provider.lastFailure, .timing)
            XCTAssertFalse(driver.value.running)
        }
        func testMissingRenderObservationsFailAfterTheBoundedStartupWindow() async throws {
            let driver = AudioTestDriver()
            let clock = AudioTestClock()
            let hostClock = AudioTestClock()
            let provider = AppleDemoAudioProvider(
                driver: driver, nowNanos: { clock.now() },
                hostNow: { AVAudioTime.hostTime(forSeconds: Double(hostClock.now()) / 1_000_000_000) })
            addTeardownBlock { await provider.close() }
            try await provider.prepare("demo:copper-lines")
            try provider.playAt(elapsedNanos: clock.now(), positionMillis: 0)
            driver.value.frame = nil
            clock.set(1_600_000_000)
            hostClock.set(1_600_000_000)
            XCTAssertEqual(provider.state.status, .failed)
            XCTAssertEqual(provider.lastFailure, .timing)
            XCTAssertFalse(driver.value.running)
        }
        func testBackwardClockAndUnexpectedEngineStopCancelOutput() async throws {
            for backward in [true, false] {
                let driver = AudioTestDriver()
                let clock = AudioTestClock()
                let provider = make(driver, clock: clock)
                try await provider.prepare("demo:copper-lines")
                try provider.playAt(elapsedNanos: clock.now(), positionMillis: 0)
                if backward { clock.set(999_999_999) } else { driver.value.running = false }
                XCTAssertEqual(provider.state.status, .failed)
                XCTAssertEqual(provider.lastFailure, backward ? .timing : .engine)
                XCTAssertFalse(driver.value.running)
                await provider.close()
            }
        }
    }

    @MainActor
    final class AVEngineDemoDriverTests: XCTestCase {
        private func pcm() throws -> DemoPCM {
            try DemoPCM.render(
                .init(
                    metadata: .init(id: "demo:offline", title: "Offline", artist: "Jamkit", durationMillis: 1000),
                    notes: [440]))
        }
        func testPublicProviderPreparesAndCancelsARealOfflineSchedule() async throws {
            func phase(_ name: String) {
                FileHandle.standardError.write(Data("Audio integration: \(name)\n".utf8))
            }
            phase("construct")
            let clock = AudioTestClock()
            let driver = try AVEngineDemoDriver(nowNanos: { clock.now() }, offline: true, diagnostics: true)
            let provider = AppleDemoAudioProvider(
                driver: driver, nowNanos: { clock.now() }, hostNow: { AVAudioTime.hostTime(forSeconds: 1) })
            addTeardownBlock { await provider.close() }
            phase("prepare")
            try await provider.prepare("demo:copper-lines")
            phase("prepared")
            let file = try XCTUnwrap(driver.temporaryFile)
            XCTAssertEqual(provider.state.status, .ready)
            XCTAssertFalse(driver.engineIsRunning)
            phase("schedule")
            try provider.playAt(elapsedNanos: clock.now() + 100_000_000, positionMillis: 0)
            XCTAssertEqual(provider.state.status, .ready)
            XCTAssertNil(provider.lastFailure)
            phase("pause")
            provider.pause()
            phase("render silence")
            for _ in 0..<4 {
                XCTAssertLessThanOrEqual(try driver.renderOffline(frames: 4096).map { abs($0) }.max()!, 0.000_001)
            }
            phase("close")
            await provider.close()
            XCTAssertFalse(FileManager.default.fileExists(atPath: file.path))
            phase("done")
        }
        func testRealOfflineEngineRendersBoundedOriginalPCMAndCleansItsPrivateFile() throws {
            let driver = try AVEngineDemoDriver(nowNanos: { 1_000_000_000 }, offline: true)
            defer { driver.close() }
            let original = try pcm()
            try driver.load(original)
            let url = try XCTUnwrap(driver.temporaryFile)
            XCTAssertTrue(FileManager.default.fileExists(atPath: url.path))
            let permissions = try FileManager.default.attributesOfItem(atPath: url.path)[.posixPermissions] as? NSNumber
            XCTAssertEqual(permissions?.intValue, 0o600)
            let stored = try AVAudioFile(forReading: url)
            let buffer = try XCTUnwrap(AVAudioPCMBuffer(pcmFormat: stored.processingFormat, frameCapacity: 4096))
            try stored.read(into: buffer, frameCount: 4096)
            XCTAssertEqual(try XCTUnwrap(buffer.floatChannelData?[0])[1000], Float(original.samples[1000]) / 32_768)
            _ = try driver.start(deadline: 1_000_000_000, frame: 0, checkedNow: 1_000_000_000)
            let samples = try driver.renderOffline(frames: 4096)
            XCTAssertEqual(samples.count, 4096)
            XCTAssertGreaterThan(samples.map { abs($0) }.max()!, 0.05)
            XCTAssertLessThanOrEqual(samples.map { abs($0) }.max()!, 0.20)
            driver.close()
            XCTAssertFalse(FileManager.default.fileExists(atPath: url.deletingLastPathComponent().path))
        }
        func testFutureScheduleStartsAfterSilenceAndStopUnschedulesIt() throws {
            let driver = try AVEngineDemoDriver(nowNanos: { 1_000_000_000 }, offline: true)
            defer { driver.close() }
            try driver.load(pcm())
            _ = try driver.start(deadline: 1_010_000_000, frame: 0, checkedNow: 1_000_000_000)
            XCTAssertLessThanOrEqual(try driver.renderOffline(frames: 128).map { abs($0) }.max()!, 0.000_001)
            XCTAssertGreaterThan(try driver.renderOffline(frames: 2048).map { abs($0) }.max()!, 0.02)
            driver.stop()
            XCTAssertLessThanOrEqual(try driver.renderOffline(frames: 512).map { abs($0) }.max()!, 0.000_001)
        }
        func testEngineStartupLatenessAdvancesFromTheRequestedPosition() throws {
            let driver = try AVEngineDemoDriver(nowNanos: { 1_200_000_000 }, offline: true)
            defer { driver.close() }
            try driver.load(pcm())
            let base = try driver.start(deadline: 1_000_000_000, frame: 2205, checkedNow: 1_000_000_000)
            XCTAssertEqual(base, 6615)
            XCTAssertGreaterThan(try driver.renderOffline(frames: 1024).map { abs($0) }.max()!, 0.02)
            XCTAssertGreaterThanOrEqual(try XCTUnwrap(driver.observation().frame), base)
        }
        func testCancelBeforeFutureDeadlineRendersOnlySilencePastThatDeadline() throws {
            let driver = try AVEngineDemoDriver(nowNanos: { 1_000_000_000 }, offline: true)
            defer { driver.close() }
            try driver.load(pcm())
            _ = try driver.start(deadline: 1_100_000_000, frame: 0, checkedNow: 1_000_000_000)
            driver.stop()
            for _ in 0..<4 {
                XCTAssertLessThanOrEqual(try driver.renderOffline(frames: 4096).map { abs($0) }.max()!, 0.000_001)
            }
        }
        func testOldCompletionCannotEndReplacementAndEndPositionDoesNotPlay() async throws {
            let driver = try AVEngineDemoDriver(nowNanos: { 1_000_000_000 }, offline: true)
            defer { driver.close() }
            try driver.load(pcm())
            _ = try driver.start(deadline: 1_000_000_000, frame: 22_000, checkedNow: 1_000_000_000)
            _ = try driver.renderOffline(frames: 512)
            driver.stop()
            _ = try driver.start(deadline: 1_000_000_000, frame: 0, checkedNow: 1_000_000_000)
            await Task.yield()
            _ = try driver.renderOffline(frames: 128)
            XCTAssertFalse(driver.observation().ended)
            let end = try driver.start(deadline: 1_000_000_000, frame: 22_050, checkedNow: 1_000_000_000)
            XCTAssertEqual(end, 22_050)
            XCTAssertTrue(driver.observation().ended)
            XCTAssertFalse(driver.engineIsRunning)
        }
    }
#endif
