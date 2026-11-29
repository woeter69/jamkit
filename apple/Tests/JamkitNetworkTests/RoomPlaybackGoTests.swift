import JamkitCore
import JamkitProtocol
import XCTest

@testable import JamkitNetwork

final class RoomPlaybackGoTests: XCTestCase, @unchecked Sendable {
    func testRealGoReadinessScheduleDriftPauseAndResampling() async throws {
        let fixture = try NetworkFixture()
        defer { fixture.close() }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(fixture.token)
        do {
            try await withJamRPCClient(endpoint: fixture.endpoint, tokens: tokens, certificate: fixture.certificate) {
                rpc in
                var create = Appljamkit_V1_CreateRoomRequest()
                create.name = "Swift software playback"
                let created = try await rpc.createRoom(create)
                let clock = ElapsedClock()
                let session = try RoomSession(
                    transport: rpc, roomID: created.roomID, participantID: "kotlin-host", nowNanos: { clock.nanos() })
                let provider = await PlaybackTestProvider(clock: { clock.nanos() })
                let controller = try await RoomPlaybackController(
                    connection: session, provider: provider, nowNanos: { clock.nanos() })
                let sessionTask = Task { try await session.run() }
                let playbackTask = Task { try await controller.run() }
                do {
                    _ = try await waitForSession(session) { $0.connection == .ready && $0.clockSamples >= 5 }
                    var play = Appljamkit_V1_ClientEvent()
                    play.play.trackID = "demo:test"
                    let submitted = try await session.submit(play)
                    XCTAssertEqual(submitted.status, .submitted)
                    _ = try await waitForSession(session) { $0.room?.playback.status == .playing }
                    let feedback = try await waitForSession(session) { $0.driftFeedback != nil }
                    XCTAssertEqual(
                        feedback.driftFeedback?.assessment.playbackStateVersion, feedback.room?.playback.stateVersion)
                    let armed = await provider.arms
                    XCTAssertFalse(armed.isEmpty)
                    let previous = await session.state
                    await controller.networkChanged()
                    _ = try await waitForSession(session) {
                        $0.clockRevision > previous.clockRevision && $0.clockSamples >= 5
                    }
                    try await waitForArms(provider, count: armed.count + 1)
                    _ = try await waitForSession(session) { $0.command?.status == .accepted }
                    var pause = Appljamkit_V1_ClientEvent()
                    pause.pause = .init()
                    let pausing = try await session.submit(pause)
                    XCTAssertEqual(pausing.status, .submitted)
                    _ = try await waitForSession(session) { $0.room?.playback.status == .paused }
                    try await waitForPlayback(controller, phase: .paused)
                    let pending = await provider.pending
                    XCTAssertNil(pending)
                    var end = Appljamkit_V1_ClientEvent()
                    end.endRoom = .init()
                    _ = try await waitForSession(session) { $0.command?.status == .accepted }
                    let ending = try await session.submit(end)
                    XCTAssertEqual(ending.status, .submitted)
                    _ = try await waitForSession(session) { $0.connection == .ended }
                    await controller.close()
                    await session.close()
                    try await playbackTask.value
                    try await sessionTask.value
                } catch {
                    let playbackState = await controller.state
                    let sessionState = await session.state
                    let observations = await provider.state
                    print(
                        "Playback failure diagnostics:", playbackState.phase, String(describing: playbackState.failure),
                        sessionState.connection, sessionState.clockSamples, observations.status,
                        sessionState.latestPrivateEvent?.error.code ?? "",
                        sessionState.latestPrivateEvent?.error.message ?? "")
                    await controller.close()
                    await session.close()
                    _ = try? await playbackTask.value
                    _ = try? await sessionTask.value
                    throw error
                }
            }
        } catch {
            await tokens.clear()
            throw error
        }
        await tokens.clear()
    }
}

@MainActor
private func waitForArms(_ provider: PlaybackTestProvider, count: Int) async throws {
    let deadline = ContinuousClock.now.advanced(by: .seconds(3))
    while ContinuousClock.now < deadline {
        if provider.arms.count >= count { return }
        try await Task.sleep(for: .milliseconds(2))
    }
    XCTFail("Software provider did not arm")
    throw SessionTestError.timeout
}
@MainActor
private func waitForPlayback(_ controller: RoomPlaybackController, phase: SyncPlaybackPhase) async throws {
    let deadline = ContinuousClock.now.advanced(by: .seconds(3))
    while ContinuousClock.now < deadline {
        if controller.state.phase == phase { return }
        try await Task.sleep(for: .milliseconds(2))
    }
    XCTFail("Playback phase did not arrive")
    throw SessionTestError.timeout
}
