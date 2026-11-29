#if canImport(AVFAudio)
    import AVFAudio
    import Foundation
    import JamkitCore
    import XCTest

    @testable import JamkitAudio

    private final class NotificationEngineObject: NSObject, @unchecked Sendable {}
    private func waitForPosting(_ signal: DispatchSemaphore) -> DispatchTimeoutResult {
        signal.wait(timeout: .now() + 1)
    }
    @MainActor
    private func waitForEnvironment(_ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now.advanced(by: .seconds(3))
        while ContinuousClock.now < deadline {
            if condition() { return }
            try await Task.sleep(for: .milliseconds(1))
        }
        XCTFail("Environment event did not arrive")
        throw AppleDemoAudioError.engine
    }
    @MainActor
    final class AppleAudioEnvironmentMonitorTests: XCTestCase {
        func testOnlyTheOwnedEngineDeliversAndStartingTwiceDoesNotDuplicateObservers() async throws {
            let center = NotificationCenter()
            let engine = NotificationEngineObject()
            var received: [AppleAudioEnvironmentChange] = []
            let monitor = AppleAudioEnvironmentMonitor(engineObject: engine, center: center) { received.append($0) }
            defer { monitor.close() }
            monitor.start()
            monitor.start()
            center.post(name: .AVAudioEngineConfigurationChange, object: NotificationEngineObject())
            try await Task.sleep(for: .milliseconds(20))
            XCTAssertTrue(received.isEmpty)
            center.post(name: .AVAudioEngineConfigurationChange, object: engine)
            XCTAssertTrue(received.isEmpty)  // Native posting never calls the owner inline.
            try await waitForEnvironment { received.count == 1 }
            XCTAssertTrue(received[0].engineChanged)
        }
        func testEngineNotificationBurstsUseOnePendingMainActorDelivery() async throws {
            let center = NotificationCenter()
            let engine = NotificationEngineObject()
            var received = 0
            let monitor = AppleAudioEnvironmentMonitor(engineObject: engine, center: center) { value in
                XCTAssertTrue(Thread.isMainThread)
                XCTAssertTrue(value.engineChanged)
                received += 1
            }
            defer { monitor.close() }
            monitor.start()
            for _ in 0..<100 { center.post(name: .AVAudioEngineConfigurationChange, object: engine) }
            XCTAssertEqual(received, 0)
            try await waitForEnvironment { received == 1 }
            try await Task.sleep(for: .milliseconds(20))
            XCTAssertEqual(received, 1)
        }
        func testBatchPreservesTheLastInterruptionAndStickyRemovalAndReset() async throws {
            var result: AppleAudioEnvironmentChange?
            let mailbox = AudioEnvironmentMailbox { result = $0 }
            defer { mailbox.close() }
            mailbox.offer(.interruption(true))
            mailbox.offer(.interruption(false))
            mailbox.offer(.interruption(true))
            mailbox.offer(.route(requiresResume: true))
            mailbox.offer(.route(requiresResume: false))
            mailbox.offer(.servicesReset)
            mailbox.offer(.servicesLost)
            try await waitForEnvironment { result != nil }
            XCTAssertEqual(result?.interrupted, true)
            XCTAssertEqual(result?.routeChanged, true)
            XCTAssertEqual(result?.routeRequiresResume, true)
            XCTAssertEqual(result?.servicesReset, true)
            XCTAssertEqual(result?.servicesAvailable, false)
        }
        func testCloseAndDeinitializationDiscardQueuedAndFutureCallbacks() async throws {
            let center = NotificationCenter()
            let engine = NotificationEngineObject()
            var received = 0
            var monitor: AppleAudioEnvironmentMonitor? = AppleAudioEnvironmentMonitor(
                engineObject: engine, center: center
            ) { _ in received += 1 }
            weak var weakMonitor = monitor
            monitor?.start()
            center.post(name: .AVAudioEngineConfigurationChange, object: engine)
            monitor?.close()
            monitor?.start()
            monitor = nil
            XCTAssertNil(weakMonitor)
            var unclosed: AppleAudioEnvironmentMonitor? = AppleAudioEnvironmentMonitor(
                engineObject: engine, center: center
            ) { _ in received += 1 }
            weak var weakUnclosed = unclosed
            unclosed?.start()
            center.post(name: .AVAudioEngineConfigurationChange, object: engine)
            unclosed = nil
            XCTAssertNil(weakUnclosed)
            center.post(name: .AVAudioEngineConfigurationChange, object: engine)
            try await Task.sleep(for: .milliseconds(30))
            XCTAssertEqual(received, 0)
        }
        func testAnInternalPostingQueueDoesNotWaitForTheMainActorOwner() async throws {
            let center = NotificationCenter()
            let engine = NotificationEngineObject()
            var received = 0
            let monitor = AppleAudioEnvironmentMonitor(engineObject: engine, center: center) { _ in received += 1 }
            defer { monitor.close() }
            monitor.start()
            let posted = DispatchSemaphore(value: 0)
            let posting = Task.detached {
                center.post(name: .AVAudioEngineConfigurationChange, object: engine)
                posted.signal()
            }
            // Deliberately keep MainActor occupied briefly. Posting must finish
            // without waiting for its owner callback on that actor.
            XCTAssertEqual(waitForPosting(posted), .success)
            XCTAssertEqual(received, 0)
            await posting.value
            try await waitForEnvironment { received == 1 }
            monitor.close()
            let late = Task.detached { center.post(name: .AVAudioEngineConfigurationChange, object: engine) }
            await late.value
            try await Task.sleep(for: .milliseconds(20))
            XCTAssertEqual(received, 1)
        }
        func testDeliveredNotificationUnschedulesARealOfflineFutureStart() async throws {
            let center = NotificationCenter()
            let driver = try AVEngineDemoDriver(nowNanos: { 1_000_000_000 }, offline: true)
            let provider = AppleDemoAudioProvider(
                driver: driver, nowNanos: { 1_000_000_000 }, hostNow: { AVAudioTime.hostTime(forSeconds: 1) })
            var delivered = false
            let monitor = AppleAudioEnvironmentMonitor(
                engineObject: driver.configurationNotificationObject, center: center
            ) { _ in
                provider.pause()
                delivered = true
            }
            addTeardownBlock {
                await monitor.close()
                await provider.close()
            }
            monitor.start()
            try await provider.prepare("demo:copper-lines")
            try provider.playAt(elapsedNanos: 1_100_000_000, positionMillis: 0)
            center.post(name: .AVAudioEngineConfigurationChange, object: driver.configurationNotificationObject)
            try await waitForEnvironment { delivered }
            XCTAssertEqual(provider.state.status, .paused)
            for _ in 0..<4 {
                XCTAssertLessThanOrEqual(try driver.renderOffline(frames: 4096).map { abs($0) }.max()!, 0.000_001)
            }
        }
    }
#endif
