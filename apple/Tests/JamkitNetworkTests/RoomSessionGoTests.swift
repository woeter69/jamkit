import Foundation
import GRPCCore
import JamkitProtocol
import XCTest

@testable import JamkitNetwork

private actor SessionStreamFaults {
    var offline = false
    var loseConfirmation = false
    private(set) var attempts = 0
    private(set) var votesSent = 0
    func begin() throws {
        attempts += 1
        if offline { throw RPCError(code: .unavailable, message: "Injected outage") }
    }
    func setOffline(_ value: Bool) { offline = value }
    func loseNextConfirmation() { loseConfirmation = true }
    func record(_ event: Appljamkit_V1_ClientEvent) {
        if case .queue(let queue)? = event.payload, queue.action == .vote { votesSent += 1 }
    }
    func drop(_ event: Appljamkit_V1_ServerEvent) -> Bool {
        if case .commandAccepted? = event.payload, loseConfirmation {
            loseConfirmation = false
            offline = true
            return true
        }
        return false
    }
}

private struct SessionFaultTransport: RoomTransport {
    let client: JamRPCClient
    let faults: SessionStreamFaults
    func connect(
        outgoing: AsyncStream<Appljamkit_V1_ClientEvent>,
        receive: @Sendable @escaping (Appljamkit_V1_ServerEvent) async throws -> Void
    ) async throws {
        try await faults.begin()
        try await client.connect(
            requestProducer: { writer in
                for await event in outgoing {
                    await faults.record(event)
                    try await writer.write(event)
                }
            },
            onResponse: { response in
                for try await event in response.messages {
                    if await faults.drop(event) {
                        throw RPCError(code: .unavailable, message: "Injected lost confirmation")
                    }
                    try await receive(event)
                }
            })
    }
}

final class RoomSessionGoTests: XCTestCase, @unchecked Sendable {
    func testManagedClockCalibrationAndResamplingWithRealGoTLS() async throws {
        let fixture = try NetworkFixture()
        defer { fixture.close() }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(fixture.token)
        try await withJamRPCClient(endpoint: fixture.endpoint, tokens: tokens, certificate: fixture.certificate) {
            rpc in
            var create = Appljamkit_V1_CreateRoomRequest()
            create.name = "Swift clock sampling"
            let created = try await rpc.createRoom(create)
            let session = try RoomSession(transport: rpc, roomID: created.roomID, participantID: "kotlin-host")
            let runner = Task { try await session.run() }
            do {
                let initial = try await waitForSession(session) { $0.connection == .ready && $0.clockSamples >= 5 }
                let estimate = try XCTUnwrap(initial.clock)
                XCTAssertEqual(estimate.samples, (initial.clockSamples + 1) / 2)
                XCTAssertGreaterThanOrEqual(estimate.roundTripNanos, 0)
                XCTAssertGreaterThan(estimate.uncertaintyNanos, 0)
                XCTAssertTrue(estimate.fresh(at: estimate.computedAtNanos))
                let server = try estimate.serverTime(local: estimate.computedAtNanos)
                XCTAssertGreaterThanOrEqual(server, 0)
                XCTAssertEqual(try estimate.localTime(server: server), estimate.computedAtNanos)
                let reset = await session.resampleClock()
                XCTAssertTrue(reset)
                let cleared = await session.state
                XCTAssertNil(cleared.clock)
                XCTAssertEqual(cleared.clockSamples, 0)
                let resampled = try await waitForSession(session) {
                    $0.clockRevision > initial.clockRevision && $0.clockSamples >= 5
                }
                XCTAssertNotNil(resampled.clock)
                var end = Appljamkit_V1_ClientEvent()
                end.endRoom = .init()
                let submitted = try await session.submit(end)
                XCTAssertEqual(submitted.status, .submitted)
                let ended = try await waitForSession(session) { $0.connection == .ended }
                XCTAssertNil(ended.clock)
                XCTAssertEqual(ended.clockSamples, 0)
                await session.close()
                try await runner.value
            } catch {
                await session.close()
                _ = try? await runner.value
                throw error
            }
        }
        await tokens.clear()
    }

    func testTwoSessionsRecoverLostRealVoteWithoutReplayingIt() async throws {
        let fixture = try NetworkFixture()
        defer { fixture.close() }
        let hostTokens = MemoryAccessTokens()
        let guestTokens = MemoryAccessTokens()
        try await hostTokens.replace(fixture.token)
        try await guestTokens.replace(fixture.guestToken)
        try await withJamRPCClient(endpoint: fixture.endpoint, tokens: hostTokens, certificate: fixture.certificate) {
            hostRPC in
            try await withJamRPCClient(
                endpoint: fixture.endpoint, tokens: guestTokens, certificate: fixture.certificate
            ) { guestRPC in
                var create = Appljamkit_V1_CreateRoomRequest()
                create.name = "Swift session recovery"
                create.collaborativePlayback = true
                let created = try await hostRPC.createRoom(create)
                var join = Appljamkit_V1_JoinRoomRequest()
                join.inviteCode = created.inviteCode
                _ = try await guestRPC.joinRoom(join)
                let faults = SessionStreamFaults()
                let host = try RoomSession(transport: hostRPC, roomID: created.roomID, participantID: "kotlin-host")
                let guest = try RoomSession(
                    transport: SessionFaultTransport(client: guestRPC, faults: faults), roomID: created.roomID,
                    participantID: "kotlin-guest", configuration: RoomSessionConfig(maxReconnects: 0))
                let hostTask = Task { try await host.run() }
                let guestTask = Task { try await guest.run() }
                do {
                    _ = try await waitForSession(host) { $0.connection == .ready }
                    let guestReady = try await waitForSession(guest) { $0.connection == .ready }
                    let initialFloor = try XCTUnwrap(guestReady.room?.stateVersion)
                    _ = try await waitForSession(host) { ($0.room?.stateVersion ?? 0) >= initialFloor }
                    let add = try await host.submit(sessionCommand())
                    XCTAssertEqual(add.status, .submitted)
                    _ = try await waitForSession(host) { $0.command?.status == .accepted }
                    _ = try await waitForSession(guest) { $0.room?.queue.items.count == 1 }
                    await faults.loseNextConfirmation()
                    var vote = Appljamkit_V1_ClientEvent()
                    vote.queue.action = .vote
                    vote.queue.itemID = "q"
                    let sent = try await guest.submit(vote)
                    XCTAssertEqual(sent.status, .submitted)
                    let parked = try await waitForSession(guest) { $0.connection == .waitingForRetry }
                    XCTAssertEqual(parked.command?.status, .uncertain)
                    XCTAssertEqual(parked.command?.requestID, sent.requestID)
                    _ = try await waitForSession(host) { $0.room?.queue.items.first?.votes == 1 }
                    try await Task.sleep(for: .milliseconds(100))
                    let attempts = await faults.attempts
                    XCTAssertEqual(attempts, 1)
                    let offlineRetry = await guest.retryConnection()
                    XCTAssertTrue(offlineRetry)
                    _ = try await waitForSession(guest) { $0.connection == .waitingForRetry && $0.retryRounds == 1 }
                    await faults.setOffline(false)
                    let reconnect = await guest.retryConnection()
                    XCTAssertTrue(reconnect)
                    let recovered = try await waitForSession(guest) { $0.connection == .ready && $0.retryRounds == 2 }
                    XCTAssertEqual(recovered.command?.status, .uncertain)
                    XCTAssertEqual(recovered.command?.requestID, sent.requestID)
                    XCTAssertEqual(recovered.room?.queue.items.first?.votes, 1)
                    let votes = await faults.votesSent
                    XCTAssertEqual(votes, 1)
                    let blocked = try await guest.submit(vote)
                    XCTAssertEqual(blocked.status, .uncertain)
                    let reviewed = await guest.acknowledgeUncertain(requestID: try XCTUnwrap(sent.requestID))
                    XCTAssertTrue(reviewed)
                    let rejoinedFloor = try XCTUnwrap(recovered.room?.stateVersion)
                    _ = try await waitForSession(host) { ($0.room?.stateVersion ?? 0) >= rejoinedFloor }
                    var end = Appljamkit_V1_ClientEvent()
                    end.endRoom = .init()
                    let ending = try await host.submit(end)
                    XCTAssertEqual(ending.status, .submitted)
                    _ = try await waitForSession(host) { $0.connection == .ended }
                    _ = try await waitForSession(guest) { $0.connection == .ended }
                    await host.close()
                    await guest.close()
                    try await hostTask.value
                    try await guestTask.value
                } catch {
                    await host.close()
                    await guest.close()
                    _ = try? await hostTask.value
                    _ = try? await guestTask.value
                    throw error
                }
            }
        }
        await hostTokens.clear()
        await guestTokens.clear()
    }
}
