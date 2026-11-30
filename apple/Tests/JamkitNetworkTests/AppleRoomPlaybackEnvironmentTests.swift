#if os(macOS)
    import AppKit
    import AVFAudio
    import Foundation
    import JamkitCore
    import XCTest

    @testable import JamkitApple
    @testable import JamkitAudio
    @testable import JamkitNetwork

    private final class EnvironmentEngineObject: NSObject, @unchecked Sendable {}
    @MainActor
    final class AppleRoomPlaybackEnvironmentTests: XCTestCase {
        private struct Rig {
            let clock: SessionTestClock
            let connection: PlaybackTestConnection
            let provider: PlaybackTestProvider
            let controller: RoomPlaybackController
            let environment: AppleRoomPlaybackEnvironment
            let paths: NetworkPathHints
            let center: NotificationCenter
            let workspace: NotificationCenter
            let audioCenter: NotificationCenter
            let engine: EnvironmentEngineObject
        }
        private func make(scheduled: Bool = false) throws -> Rig {
            let clock = SessionTestClock()
            clock.set(1_000_000_000)
            let connection = PlaybackTestConnection(
                try playbackRoom(playbackRemote(scheduled ? .scheduled : .playing, start: 2_500_000_000)))
            let provider = PlaybackTestProvider { clock.now() }
            let controller = try RoomPlaybackController(
                connection: connection, provider: provider, nowNanos: { clock.now() })
            let paths = NetworkPathHints(observesSystem: false)
            let center = NotificationCenter()
            let workspace = NotificationCenter()
            let audioCenter = NotificationCenter()
            let engine = EnvironmentEngineObject()
            let environment = try AppleRoomPlaybackEnvironment(
                controller: controller, foreground: true, paths: paths, center: center, workspaceCenter: workspace,
                makeAudioMonitor: {
                    AppleAudioEnvironmentMonitor(engineObject: engine, center: audioCenter, onChange: $0)
                })
            environment.start()
            environment.start()
            let task = Task { try await controller.run() }
            addTeardownBlock {
                await connection.finish()
                await environment.close()
                await controller.close()
                _ = try? await task.value
            }
            return Rig(
                clock: clock, connection: connection, provider: provider, controller: controller,
                environment: environment, paths: paths, center: center, workspace: workspace, audioCenter: audioCenter,
                engine: engine)
        }
        private func calibrate(_ rig: Rig, samples: Int = 5) throws {
            let estimate = try playbackEstimate(at: rig.clock.now())
            rig.connection.change {
                $0.clock = estimate
                $0.clockSamples = samples
            }
        }
        private func recover(_ rig: Rig) async throws {
            rig.paths.offerForTesting(true)
            try await waitForPlayback { rig.connection.resets == 1 && !rig.environment.state.resettingClock }
            try calibrate(rig)
            try await waitForPlayback { rig.provider.arms.count == 1 }
        }
        func testOwnedEngineNotificationsStopOutputAndRequireANewAudioOwner() async throws {
            let rig = try make(scheduled: true)
            try await recover(rig)
            rig.audioCenter.post(name: .AVAudioEngineConfigurationChange, object: EnvironmentEngineObject())
            try await Task.sleep(for: .milliseconds(20))
            XCTAssertNotNil(rig.provider.pending)
            rig.audioCenter.post(name: .AVAudioEngineConfigurationChange, object: rig.engine)
            try await waitForPlayback { rig.environment.state.blockers.contains(.audioRestartRequired) }
            XCTAssertTrue(rig.environment.state.blockers.contains(.localResumeRequired))
            XCTAssertNil(rig.provider.pending)
            XCTAssertFalse(rig.environment.resume())
            XCTAssertEqual(rig.provider.arms.count, 1)
        }
        func testWorkspaceSleepCancelsBeforeReturningAndWakeRequiresNewCalibration() async throws {
            let rig = try make(scheduled: true)
            try await recover(rig)
            // Normal desktop focus loss must not behave like system sleep.
            rig.center.post(name: NSApplication.didResignActiveNotification, object: nil)
            XCTAssertNotNil(rig.provider.pending)
            rig.workspace.post(name: NSWorkspace.willSleepNotification, object: nil)
            XCTAssertNil(rig.provider.pending)
            XCTAssertTrue(rig.environment.state.blockers.contains(.inactive))
            rig.workspace.post(name: NSWorkspace.didWakeNotification, object: nil)
            try await waitForPlayback { rig.connection.resets == 2 && !rig.environment.state.resettingClock }
            try calibrate(rig, samples: 4)
            try await Task.sleep(for: .milliseconds(40))
            XCTAssertEqual(rig.provider.arms.count, 1)
            try calibrate(rig)
            try await waitForPlayback { rig.provider.arms.count == 2 }
        }
        func testConflatedLostAndRestoredPathStillInvalidatesTheOldClock() async throws {
            let rig = try make(scheduled: true)
            try await recover(rig)
            rig.paths.offerForTesting(false)
            rig.paths.offerForTesting(true)
            try await waitForPlayback { rig.connection.resets == 2 && !rig.environment.state.resettingClock }
            XCTAssertNil(rig.provider.pending)
            XCTAssertEqual(rig.provider.arms.count, 1)
            try calibrate(rig)
            try await waitForPlayback { rig.provider.arms.count == 2 }
        }
        func testCloseJoinsPathIntakeAndDiscardsLateNativeEvents() async throws {
            let rig = try make(scheduled: true)
            try await recover(rig)
            rig.paths.offerForTesting(true)
            rig.audioCenter.post(name: .AVAudioEngineConfigurationChange, object: rig.engine)
            await rig.environment.close()
            XCTAssertNil(rig.provider.pending)
            XCTAssertTrue(rig.environment.state.blockers.contains(.closed))
            rig.environment.start()
            rig.workspace.post(name: NSWorkspace.didWakeNotification, object: nil)
            rig.paths.offerForTesting(true)
            rig.audioCenter.post(name: .AVAudioEngineConfigurationChange, object: rig.engine)
            try await Task.sleep(for: .milliseconds(30))
            XCTAssertEqual(rig.provider.arms.count, 1)
            XCTAssertFalse(rig.environment.resume())
        }
        func testNativePathMonitorDeliversAnInitialHintAndClosesItsStream() async throws {
            let paths = NetworkPathHints()
            defer { paths.close() }
            let stream = paths.events
            paths.start()
            let received = try await withThrowingTaskGroup(of: Bool.self) { group in
                group.addTask {
                    var iterator = stream.makeAsyncIterator()
                    return await iterator.next() != nil
                }
                group.addTask {
                    try await Task.sleep(for: .seconds(5))
                    throw SessionTestError.timeout
                }
                defer { group.cancelAll() }
                return try await group.next()!
            }
            XCTAssertTrue(received)
            paths.close()
            var remaining = 0
            for await _ in stream { remaining += 1 }
            XCTAssertLessThanOrEqual(remaining, 1)
        }
        func testPublicOwnerBindsItsActualProviderAndClosesBeforeAnyOutput() async throws {
            let connection = PlaybackTestConnection(try playbackRoom())
            let driver = try AVEngineDemoDriver(nowNanos: { 1_000_000_000 }, offline: true)
            let provider = AppleDemoAudioProvider(driver: driver, nowNanos: { 1_000_000_000 })
            let controller = try RoomPlaybackController(
                connection: connection, provider: provider, nowNanos: { 1_000_000_000 })
            let environment = try AppleRoomPlaybackEnvironment(controller: controller, provider: provider)
            environment.start()
            await environment.close()
            XCTAssertTrue(environment.state.blockers.contains(.closed))
            XCTAssertFalse(driver.engineIsRunning)
            XCTAssertNil(driver.temporaryFile)
            await controller.close()
            await provider.close()
        }
        func testPublicAdapterRejectsADifferentProviderBeforeChangingTheController() async throws {
            let rig = try make()
            let driver = try AVEngineDemoDriver(nowNanos: { 1_000_000_000 }, offline: true)
            let other = AppleDemoAudioProvider(driver: driver, nowNanos: { 1_000_000_000 })
            addTeardownBlock { await other.close() }
            let pauses = rig.provider.pauses
            XCTAssertThrowsError(try AppleRoomPlaybackEnvironment(controller: rig.controller, provider: other)) {
                XCTAssertTrue($0 is ApplePlaybackEnvironmentError)
            }
            XCTAssertEqual(rig.provider.pauses, pauses)
        }
    }
#endif
