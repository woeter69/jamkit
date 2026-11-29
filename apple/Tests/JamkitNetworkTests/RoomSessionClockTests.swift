import JamkitCore
import JamkitProtocol
import XCTest

@testable import JamkitNetwork

private func waitForProbe(_ transport: SessionTestTransport, after id: UInt64 = 0) async throws
    -> Appljamkit_V1_ClockProbe
{
    let deadline = ContinuousClock.now.advanced(by: .seconds(3))
    while ContinuousClock.now < deadline {
        let sent = await transport.sent
        if let probe = sent.compactMap({ event -> Appljamkit_V1_ClockProbe? in
            if case .clockProbe(let value)? = event.payload, value.probeID > id { return value }
            return nil
        }).first {
            return probe
        }
        try await Task.sleep(for: .milliseconds(1))
    }
    XCTFail("Managed probe not sent")
    throw SessionTestError.timeout
}

private func clockResponse(_ probe: Appljamkit_V1_ClockProbe) -> SessionEvent {
    var event = sessionEnvelope()
    event.clockReply.probeID = probe.probeID
    event.clockReply.clientSendElapsedNanos = probe.clientSendElapsedNanos
    event.clockReply.serverReceiveElapsedNanos = probe.clientSendElapsedNanos + 2_000_000
    event.clockReply.serverSendElapsedNanos = event.clockReply.serverReceiveElapsedNanos
    return event
}

final class RoomSessionClockTests: XCTestCase, @unchecked Sendable {
    private func make(
        _ transport: SessionTestTransport, clock: SessionTestClock, reconnects: Int = 0,
        sampling: Bool = true, capacity: Int = 32
    ) throws -> RoomSession {
        let session = try RoomSession(
            transport: transport, roomID: "room", participantID: "host",
            configuration: RoomSessionConfig(
                maxReconnects: reconnects, outgoingCapacity: capacity, silenceTimeoutMillis: 60_000,
                clockSampling: sampling), nowNanos: { clock.now() }, retryDelay: { _ in .zero })
        let task = Task { try await session.run() }
        addTeardownBlock {
            await session.close()
            _ = try? await task.value
            await transport.clearReceivers()
        }
        return session
    }
    private func calibrate(
        _ session: RoomSession, transport: SessionTestTransport, clock: SessionTestClock, after id: UInt64 = 0
    ) async throws -> Appljamkit_V1_ClockProbe {
        var lastID = id
        var last = Appljamkit_V1_ClockProbe()
        for count in 1...5 {
            last = try await waitForProbe(transport, after: lastID)
            clock.set(last.clientSendElapsedNanos + 2_000_000)
            await transport.emit(clockResponse(last))
            _ = try await waitForSession(session) { $0.clockSamples == count }
            lastID = last.probeID
        }
        return last
    }
    func testManagedCalibrationDoesNotDependOnConsumingUpdates() async throws {
        let transport = SessionTestTransport()
        let clock = SessionTestClock()
        let session = try make(transport, clock: clock)
        let updates = try await session.updates()
        _ = try await calibrate(session, transport: transport, clock: clock)
        let state = await session.state
        XCTAssertEqual(state.connection, .ready)
        XCTAssertEqual(state.clockSamples, 5)
        XCTAssertEqual(state.clock?.samples, 3)
        XCTAssertEqual(state.clock?.offsetNanos, 1_000_000)
        XCTAssertEqual(state.clock?.roundTripNanos, 2_000_000)
        var iterator = updates.makeAsyncIterator()
        let conflated = await iterator.next()
        XCTAssertEqual(conflated?.clockSamples, 5)
        let sent = await transport.sent
        XCTAssertEqual(sent.filter { if case .clockProbe? = $0.payload { true } else { false } }.count, 5)
        for event in sent {
            guard case .clockProbe? = event.payload else { continue }
            XCTAssertEqual(event.clockID, "clock")
            XCTAssertEqual(event.roomSessionID, "session")
            XCTAssertEqual(event.requestID, "")
        }
    }
    func testUnknownAndDuplicateRepliesLeaveCurrentProbePending() async throws {
        let transport = SessionTestTransport()
        let clock = SessionTestClock()
        let session = try make(transport, clock: clock)
        let first = try await waitForProbe(transport)
        var unknown = clockResponse(first)
        unknown.clockReply.probeID += 10
        await transport.emit(unknown)
        clock.set(2_000_000)
        await transport.emit(clockResponse(first))
        _ = try await waitForSession(session) { $0.clockSamples == 1 }
        let second = try await waitForProbe(transport, after: first.probeID)
        await transport.emit(clockResponse(first))
        clock.set(second.clientSendElapsedNanos + 2_000_000)
        await transport.emit(clockResponse(second))
        _ = try await waitForSession(session) { $0.clockSamples == 2 }
    }
    func testResamplingClearsClockAndDoesNotReuseProbeIDs() async throws {
        let transport = SessionTestTransport()
        let clock = SessionTestClock()
        let session = try make(transport, clock: clock)
        let old = try await calibrate(session, transport: transport, clock: clock)
        let previous = await session.state
        let reset = await session.resampleClock()
        XCTAssertTrue(reset)
        let cleared = await session.state
        XCTAssertNil(cleared.clock)
        XCTAssertEqual(cleared.clockSamples, 0)
        XCTAssertEqual(cleared.clockRevision, previous.clockRevision + 1)
        let fresh = try await waitForProbe(transport, after: old.probeID)
        await transport.emit(clockResponse(old))
        clock.set(fresh.clientSendElapsedNanos + 2_000_000)
        await transport.emit(clockResponse(fresh))
        _ = try await waitForSession(session) { $0.clockSamples == 1 }
    }
    func testFreshnessExpiresWhileRoomRemainsReadyAndPeriodicProbeContinues() async throws {
        let transport = SessionTestTransport()
        let clock = SessionTestClock()
        let session = try make(transport, clock: clock)
        let last = try await calibrate(session, transport: transport, clock: clock)
        clock.set(1_010_000_000)
        let periodic = try await waitForProbe(transport, after: last.probeID)
        XCTAssertGreaterThan(periodic.probeID, last.probeID)
        // No reply: the pending exchange expires; existing estimates must age
        // out even without additional incoming events or state collectors.
        clock.set(11_010_000_001)
        let expired = try await waitForSession(session) { $0.clock == nil && $0.clockSamples == 0 }
        XCTAssertEqual(expired.connection, .ready)
        let replacement = try await waitForProbe(transport, after: periodic.probeID)
        XCTAssertGreaterThan(replacement.probeID, periodic.probeID)
    }
    func testReconnectDiscardsSamplesAndRetainsProbeCounter() async throws {
        let transport = SessionTestTransport([.some(.init()), .some(.init())])
        let clock = SessionTestClock()
        let session = try make(transport, clock: clock, reconnects: 1)
        let old = try await calibrate(session, transport: transport, clock: clock)
        let previous = await session.state
        await transport.drop()
        let recovered = try await waitForSession(session) { $0.connection == .ready && $0.reconnects == 1 }
        XCTAssertNil(recovered.clock)
        XCTAssertEqual(recovered.clockSamples, 0)
        XCTAssertGreaterThan(recovered.clockRevision, previous.clockRevision)
        _ = try await calibrate(session, transport: transport, clock: clock, after: old.probeID)
        await session.close()
        let closed = await session.state
        XCTAssertNil(closed.clock)
        XCTAssertEqual(closed.clockSamples, 0)
    }
    func testMalformedMatchedReplyFailsRecoveryAndClearsTiming() async throws {
        let transport = SessionTestTransport()
        let clock = SessionTestClock()
        let session = try make(transport, clock: clock)
        let probe = try await waitForProbe(transport)
        var event = clockResponse(probe)
        event.clockReply.serverSendElapsedNanos = -1
        await transport.emit(event)
        let failed = try await waitForSession(session) { $0.connection == .failed }
        XCTAssertNil(failed.clock)
        XCTAssertEqual(failed.clockSamples, 0)
        let retry = await session.retryConnection()
        XCTAssertFalse(retry)
    }
    func testSamplingQueuePressureParksWithoutClaimingProtocolFailure() async throws {
        let transport = SessionTestTransport(consumes: false)
        let clock = SessionTestClock()
        let session = try make(transport, clock: clock, capacity: 1)
        let failed = try await waitForSession(session) { $0.connection == .waitingForRetry }
        XCTAssertNil(failed.clock)
        XCTAssertEqual(failed.clockSamples, 0)
        let active = await transport.active
        XCTAssertEqual(active, 0)
    }
    func testManagedProbesCannotBeBypassedAndSamplingCanBeDisabled() async throws {
        for sampling in [true, false] {
            let transport = SessionTestTransport()
            let clock = SessionTestClock()
            let session = try make(transport, clock: clock, sampling: sampling)
            _ = try await waitForSession(session) { $0.connection == .ready }
            var event = Appljamkit_V1_ClientEvent()
            event.clockProbe.probeID = 900
            let sent = try await session.sendSignal(event)
            XCTAssertEqual(sent, !sampling)
            let reset = await session.resampleClock()
            XCTAssertEqual(reset, sampling)
            await session.close()
        }
    }

    func testBackwardClockBetweenPollsInvalidatesTimingBeforeAnotherEvent() async throws {
        let transport = SessionTestTransport()
        let clock = SessionTestClock()
        let session = try make(transport, clock: clock)
        _ = try await calibrate(session, transport: transport, clock: clock)
        clock.set(500_000_000)
        _ = try await waitForSession(session) { $0.clock?.computedAtNanos == 500_000_000 }
        // Still later than the newest reply, but earlier than the last poll.
        clock.set(400_000_000)
        let parked = try await waitForSession(session) { $0.connection == .waitingForRetry }
        XCTAssertNil(parked.clock)
        XCTAssertEqual(parked.clockSamples, 0)
    }

    func testBackwardClockCannotSendAnUntrackedMutation() async throws {
        let transport = SessionTestTransport()
        let clock = SessionTestClock()
        let session = try make(transport, clock: clock)
        _ = try await calibrate(session, transport: transport, clock: clock)
        clock.set(500_000_000)
        _ = try await waitForSession(session) { $0.clock?.computedAtNanos == 500_000_000 }
        clock.set(400_000_000)
        do {
            let result = try await session.submit(sessionCommand())
            // The watchdog may detect the clock change before submit executes.
            XCTAssertEqual(result.status, .notReady)
        } catch {
            XCTAssertEqual(error as? RoomFailure, .timeout)
        }
        let sent = await transport.sent
        XCTAssertFalse(sent.contains { if case .queue? = $0.payload { true } else { false } })
        _ = try await waitForSession(session) { $0.connection == .waitingForRetry }
    }
}
