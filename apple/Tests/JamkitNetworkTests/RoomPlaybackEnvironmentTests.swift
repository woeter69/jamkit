import JamkitCore
import XCTest

@testable import JamkitNetwork

@MainActor
final class RoomPlaybackEnvironmentTests: XCTestCase {
    private struct Rig {
        let clock: SessionTestClock
        let connection: PlaybackTestConnection
        let provider: PlaybackTestProvider
        let controller: RoomPlaybackController
        let environment: RoomPlaybackEnvironment
    }
    private func make(preparing: Bool = false, scheduled: Bool = false) throws -> Rig {
        let clock = SessionTestClock()
        clock.set(1_000_000_000)
        let remote = playbackRemote(preparing ? .preparing : scheduled ? .scheduled : .playing, start: 2_500_000_000)
        let connection = PlaybackTestConnection(try playbackRoom(remote))
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try RoomPlaybackController(
            connection: connection, provider: provider, nowNanos: { clock.now() })
        let environment = RoomPlaybackEnvironment(controller: controller, foreground: true)
        let task = Task { try await controller.run() }
        addTeardownBlock {
            await connection.finish()
            await environment.close()
            await controller.close()
            _ = try? await task.value
        }
        return Rig(
            clock: clock, connection: connection, provider: provider, controller: controller, environment: environment)
    }
    private func calibrate(_ rig: Rig, samples: Int = 5) throws {
        let estimate = try playbackEstimate(at: rig.clock.now())
        rig.connection.change {
            $0.clock = estimate
            $0.clockSamples = samples
        }
    }
    private func recover(_ rig: Rig) async throws {
        rig.environment.receive(.networkAvailable(true))
        try await waitForPlayback { rig.connection.resets == 1 && !rig.environment.state.resettingClock }
        try calibrate(rig)
        try await waitForPlayback { rig.provider.arms.count == 1 }
    }
    func testStartupNeedsAnInitialPathAndFiveNewClockSamples() async throws {
        let rig = try make()
        try await waitForPlayback { rig.controller.state.phase == .suspended }
        XCTAssertEqual(rig.environment.state.blockers, [.networkUnavailable])
        XCTAssertTrue(rig.provider.arms.isEmpty)
        rig.environment.receive(.networkAvailable(true))
        try await waitForPlayback { rig.connection.resets == 1 && !rig.environment.state.resettingClock }
        try calibrate(rig, samples: 4)
        try await Task.sleep(for: .milliseconds(40))
        XCTAssertTrue(rig.provider.arms.isEmpty)
        try calibrate(rig)
        try await waitForPlayback { rig.provider.arms.count == 1 }
        XCTAssertFalse(rig.connection.signals.contains { if case .play? = $0.payload { true } else { false } })
    }
    func testExhaustedClockRevisionCannotReleaseAnEnvironmentHoldUsingOldSamples() async throws {
        let rig = try make()
        rig.connection.rejectsResets = true
        rig.connection.change { $0.clockRevision = .max }
        try await waitForPlayback { rig.controller.state.phase == .failed }
        rig.environment.receive(.networkAvailable(true))
        try await waitForPlayback { rig.connection.resets == 1 && !rig.environment.state.resettingClock }
        XCTAssertTrue(rig.provider.arms.isEmpty)
        try await waitForPlayback { rig.controller.state.phase == .failed }
        XCTAssertEqual(rig.controller.state.failure, .timing)
        try calibrate(rig)
        rig.environment.resume()
        try await Task.sleep(for: .milliseconds(40))
        XCTAssertTrue(rig.provider.arms.isEmpty)
    }
    func testRouteChangeCancelsAnArmedStartBeforeReturningAndRequiresLocalResume() async throws {
        let rig = try make(scheduled: true)
        try await recover(rig)
        XCTAssertNotNil(rig.provider.pending)
        rig.environment.receive(.routeChanged)
        XCTAssertNil(rig.provider.pending)
        XCTAssertTrue(rig.environment.state.canResume)
        await rig.controller.resume()  // The legacy clock hint cannot release an environment hold.
        try calibrate(rig)
        try await Task.sleep(for: .milliseconds(40))
        XCTAssertEqual(rig.provider.arms.count, 1)
        XCTAssertTrue(rig.environment.resume())
        try await waitForPlayback { rig.connection.resets == 3 && !rig.environment.state.resettingClock }
        try calibrate(rig)
        try await waitForPlayback { rig.provider.arms.count == 2 }
    }
    func testInterruptionEndNeverAutomaticallyRestartsOutput() async throws {
        let rig = try make()
        try await recover(rig)
        rig.environment.receive(.interruptionBegan)
        XCTAssertEqual(rig.provider.state.status, .paused)
        XCTAssertTrue(rig.environment.state.blockers.contains(.interruption))
        rig.environment.receive(.interruptionEnded)
        XCTAssertTrue(rig.environment.state.canResume)
        rig.environment.receive(.networkAvailable(true))
        try await Task.sleep(for: .milliseconds(40))
        XCTAssertEqual(rig.provider.arms.count, 1)
        XCTAssertTrue(rig.environment.resume())
        try await waitForPlayback { rig.connection.resets == 2 && !rig.environment.state.resettingClock }
        try calibrate(rig)
        try await waitForPlayback { rig.provider.arms.count == 2 }
    }
    func testExplicitResumeCanRetryWhenTheLegacyInterruptionEndIsMissing() async throws {
        let rig = try make()
        try await recover(rig)
        rig.environment.receive(.interruptionBegan)
        XCTAssertTrue(rig.environment.state.canResume)
        XCTAssertEqual(rig.provider.state.status, .paused)
        XCTAssertTrue(rig.environment.resume())
        try await waitForPlayback { rig.connection.resets == 2 && !rig.environment.state.resettingClock }
        try calibrate(rig)
        try await waitForPlayback { rig.provider.arms.count == 2 }
        XCTAssertFalse(rig.connection.signals.contains { if case .play? = $0.payload { true } else { false } })
    }
    func testNetworkBurstsKeepOneResetInFlightAndOnePendingRecovery() async throws {
        let rig = try make()
        try await recover(rig)
        rig.connection.holdsResets = true
        rig.environment.receive(.networkAvailable(true))
        try await waitForPlayback { rig.connection.resets == 2 }
        for _ in 0..<100 { rig.environment.receive(.networkAvailable(true)) }
        XCTAssertEqual(rig.connection.resets, 2)
        XCTAssertEqual(rig.provider.arms.count, 1)
        rig.connection.releaseResets()
        try await waitForPlayback { rig.connection.resets == 3 && !rig.environment.state.resettingClock }
        XCTAssertEqual(rig.provider.arms.count, 1)
        try calibrate(rig)
        try await waitForPlayback { rig.provider.arms.count == 2 }
    }
    func testAnOldSuspendedResetCannotReleaseANewerRouteHold() async throws {
        let rig = try make()
        try await recover(rig)
        rig.connection.holdsResets = true
        rig.environment.receive(.networkAvailable(true))
        try await waitForPlayback { rig.connection.resets == 2 }
        rig.environment.receive(.routeChanged)
        rig.connection.releaseResets()
        try await waitForPlayback { !rig.environment.state.resettingClock }
        try calibrate(rig)
        try await Task.sleep(for: .milliseconds(40))
        XCTAssertEqual(rig.provider.arms.count, 1)
        XCTAssertTrue(rig.environment.state.canResume)
    }
    func testLostAndResetAudioServicesRequireReplacingTheAudioOwner() async throws {
        let directReset = try make()
        try await recover(directReset)
        directReset.environment.receive(.audioRestartRequired)
        XCTAssertTrue(directReset.environment.state.blockers.contains(.localResumeRequired))
        XCTAssertFalse(directReset.environment.resume())
        let rig = try make()
        try await recover(rig)
        rig.environment.receive(.audioServicesLost)
        XCTAssertEqual(rig.provider.state.status, .paused)
        XCTAssertFalse(rig.environment.resume())
        rig.environment.receive(.audioRestartRequired)
        rig.environment.receive(.foreground(true))
        rig.environment.receive(.networkAvailable(true))
        XCTAssertTrue(rig.environment.state.blockers.contains(.audioRestartRequired))
        XCTAssertFalse(rig.environment.resume())
        XCTAssertEqual(rig.provider.arms.count, 1)
    }
    func testCloseJoinsTheResetAndCannotReleaseOutputAfterCancellation() async throws {
        let rig = try make()
        try await recover(rig)
        rig.connection.holdsResets = true
        rig.environment.receive(.networkAvailable(true))
        try await waitForPlayback { rig.connection.resets == 2 }
        var finished = false
        let closing = Task {
            await rig.environment.close()
            finished = true
        }
        try await waitForPlayback { rig.environment.state.blockers.contains(.closed) }
        XCTAssertFalse(finished)
        rig.connection.releaseResets()
        await closing.value
        XCTAssertTrue(finished)
        try calibrate(rig)
        rig.environment.receive(.networkAvailable(true))
        XCTAssertFalse(rig.environment.resume())
        try await Task.sleep(for: .milliseconds(40))
        XCTAssertEqual(rig.provider.arms.count, 1)
    }
    func testInactivePreparationIsCanceledAndForegroundRecoveryJoinsIt() async throws {
        let rig = try make(preparing: true)
        rig.provider.preparationDelay = .seconds(60)
        rig.environment.receive(.networkAvailable(true))
        try await waitForPlayback { rig.connection.resets == 1 && !rig.environment.state.resettingClock }
        try calibrate(rig)
        try await waitForPlayback { rig.provider.activePreparations == 1 }
        rig.environment.receive(.foreground(false))
        try await waitForPlayback { rig.provider.activePreparations == 0 }
        XCTAssertTrue(rig.environment.state.blockers.contains(.inactive))
        XCTAssertFalse(rig.environment.resume())
        rig.provider.preparationDelay = .zero
        rig.environment.receive(.foreground(true))
        try await waitForPlayback { rig.connection.resets == 2 && !rig.environment.state.resettingClock }
        try calibrate(rig)
        try await waitForPlayback {
            rig.connection.signals.contains { if case .readiness? = $0.payload { true } else { false } }
        }
        XCTAssertEqual(rig.provider.maximumPreparations, 1)
        XCTAssertEqual(rig.provider.cancellations, 1)
    }
}
