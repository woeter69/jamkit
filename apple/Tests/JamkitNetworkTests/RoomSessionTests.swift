import Foundation
import GRPCCore
import JamkitProtocol
import XCTest

@testable import JamkitNetwork

typealias SessionEvent = Appljamkit_V1_ServerEvent
typealias SessionReceiver = @Sendable (SessionEvent) async throws -> Void

func sessionEnvelope(sequence: UInt64 = 0, version: UInt64 = 3) -> SessionEvent {
    var e = SessionEvent()
    e.clockID = "clock"
    e.roomSessionID = "session"
    e.serverElapsedNanos = 100
    e.sequence = sequence
    e.stateVersion = version
    return e
}
func sessionSnapshot(sequence: UInt64 = 4, version: UInt64 = 3) -> SessionEvent {
    var e = sessionEnvelope(sequence: sequence, version: version)
    e.snapshot.roomID = "room"
    e.snapshot.hostID = "host"
    e.snapshot.participantIds = ["host"]
    e.snapshot.clockID = e.clockID
    e.snapshot.roomSessionID = e.roomSessionID
    e.snapshot.lastSequence = sequence
    e.snapshot.stateVersion = version
    e.snapshot.playback.clockID = e.clockID
    e.snapshot.playback.roomSessionID = e.roomSessionID
    e.snapshot.playback.status = .idle
    e.snapshot.playback.generation = 2
    return e
}
func sessionBoundary(sequence: UInt64 = 4, version: UInt64 = 3) -> SessionEvent {
    var e = sessionEnvelope()
    e.recoveryComplete.throughSequence = sequence
    e.recoveryComplete.stateVersion = version
    e.recoveryComplete.playbackGeneration = 2
    return e
}
func sessionCommand() -> Appljamkit_V1_ClientEvent {
    var e = Appljamkit_V1_ClientEvent()
    e.queue.action = .add
    e.queue.item.id = "q"
    e.queue.item.provider = "demo"
    e.queue.item.trackID = "demo:test"
    e.queue.item.durationMillis = 30_000
    return e
}

actor SessionTestTransport: RoomTransport {
    struct Recovery: Sendable {
        var sequence: UInt64 = 4
        var version: UInt64 = 3
        var boundary = true
    }
    let recoveries: [Recovery?]
    let consumes: Bool
    let wrapsErrors: Bool
    private(set) var attempts = 0
    private(set) var active = 0
    private(set) var maximumActive = 0
    private(set) var sent: [Appljamkit_V1_ClientEvent] = []
    private var pipes: [Int: AsyncThrowingStream<SessionEvent, any Error>.Continuation] = [:]
    private var receivers: [Int: SessionReceiver] = [:]

    init(_ recoveries: [Recovery?] = [.some(.init())], consumes: Bool = true, wrapsErrors: Bool = false) {
        self.recoveries = recoveries
        self.consumes = consumes
        self.wrapsErrors = wrapsErrors
    }
    func connect(outgoing: AsyncStream<Appljamkit_V1_ClientEvent>, receive: @escaping SessionReceiver) async throws {
        let index = attempts
        attempts += 1
        active += 1
        maximumActive = max(maximumActive, active)
        let (incoming, pipe) = AsyncThrowingStream<SessionEvent, any Error>.makeStream(
            bufferingPolicy: .bufferingOldest(128))
        pipes[index] = pipe
        receivers[index] = receive
        defer {
            pipe.finish()
            pipes.removeValue(forKey: index)
            active -= 1
        }
        if index < recoveries.count, let recovery = recoveries[index] {
            pipe.yield(sessionSnapshot(sequence: recovery.sequence, version: recovery.version))
            if recovery.boundary { pipe.yield(sessionBoundary(sequence: recovery.sequence, version: recovery.version)) }
        }
        let consumes = self.consumes
        let wrapsErrors = self.wrapsErrors
        try await withThrowingTaskGroup(of: Void.self) { group in
            group.addTask {
                do {
                    for try await event in incoming { try await receive(event) }
                } catch {
                    if wrapsErrors, !Task.isCancelled {
                        throw RPCError(code: .internalError, message: "Wrapped receive failure", cause: error)
                    }
                    throw error
                }
                throw RPCError(code: .unavailable, message: "Fixture ended")
            }
            if consumes {
                group.addTask {
                    for await event in outgoing { await self.record(event) }
                    try await Task.sleep(for: .seconds(60))
                }
            }
            defer { group.cancelAll() }
            _ = try await group.next()
        }
    }
    private func record(_ event: Appljamkit_V1_ClientEvent) { if sent.count < 512 { sent.append(event) } }
    func emit(_ event: SessionEvent) { pipes[attempts - 1]?.yield(event) }
    func drop(_ code: RPCError.Code = .unavailable) {
        pipes[attempts - 1]?.finish(throwing: RPCError(code: code, message: "Fixture failure"))
    }
    func stale(_ event: SessionEvent, attempt: Int) async throws { try await receivers[attempt]?(event) }
    func clearReceivers() { receivers.removeAll() }
}

final class SessionTestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var value: Int64 = 0
    func now() -> Int64 {
        lock.lock()
        defer { lock.unlock() }
        return value
    }
    func set(_ value: Int64) {
        lock.lock()
        self.value = value
        lock.unlock()
    }
}

enum SessionTestError: Error { case timeout }
func waitForSession(
    _ session: RoomSession, file: StaticString = #filePath, line: UInt = #line,
    _ predicate: @Sendable (RoomSessionState) -> Bool
) async throws -> RoomSessionState {
    let deadline = ContinuousClock.now.advanced(by: .seconds(3))
    while ContinuousClock.now < deadline {
        let value = await session.state
        if predicate(value) { return value }
        try await Task.sleep(for: .milliseconds(1))
    }
    XCTFail("Session condition not reached", file: file, line: line)
    throw SessionTestError.timeout
}

final class RoomSessionTests: XCTestCase, @unchecked Sendable {
    private func start(_ session: RoomSession) -> Task<Void, any Error> {
        let task = Task { try await session.run() }
        addTeardownBlock {
            await session.close()
            _ = try? await task.value
        }
        return task
    }
    private func make(
        _ transport: SessionTestTransport, reconnects: Int = 0, clock: SessionTestClock? = nil,
        config: RoomSessionConfig? = nil
    ) throws -> RoomSession {
        addTeardownBlock { await transport.clearReceivers() }
        let configuration = try config ?? RoomSessionConfig(maxReconnects: reconnects, clockSampling: false)
        let source: (@Sendable () -> Int64)?
        if let clock { source = { clock.now() } } else { source = nil }
        return try RoomSession(
            transport: transport, roomID: "room", participantID: "host",
            configuration: configuration, nowNanos: source, retryDelay: { _ in .zero })
    }
    private func submission(_ session: RoomSession) async throws -> String {
        let result = try await session.submit(sessionCommand())
        XCTAssertEqual(result.status, .submitted)
        return try XCTUnwrap(result.requestID)
    }

    func testRecoveryBoundaryBlocksCommandsAndRunIsSingleUse() async throws {
        let transport = SessionTestTransport([.some(.init(boundary: false))])
        let session = try make(transport)
        let task = start(session)
        _ = try await waitForSession(session) { $0.room != nil }
        let before = try await session.submit(sessionCommand())
        XCTAssertEqual(before.status, .notReady)
        await transport.emit(sessionBoundary())
        _ = try await waitForSession(session) { $0.connection == .ready }
        _ = try await submission(session)
        let busy = try await session.submit(sessionCommand())
        XCTAssertEqual(busy.status, .busy)
        await session.close()
        try await task.value
        do {
            try await session.run()
            XCTFail("Session restarted")
        } catch { XCTAssertTrue(error is RoomSessionError) }
        let active = await transport.active
        XCTAssertEqual(active, 0)
    }

    func testAcceptedCommandWaitsForSharedCatchup() async throws {
        let transport = SessionTestTransport()
        let session = try make(transport)
        _ = start(session)
        _ = try await waitForSession(session) { $0.connection == .ready }
        let id = try await submission(session)
        var ack = sessionEnvelope(version: 5)
        ack.commandAccepted.requestID = id
        ack.commandAccepted.throughSequence = 6
        ack.commandAccepted.stateVersion = 5
        await transport.emit(ack)
        _ = try await waitForSession(session) { $0.latestPrivateEvent?.commandAccepted.requestID == id }
        let pending = await session.state
        XCTAssertEqual(pending.command?.status, .pending)
        XCTAssertEqual(pending.room?.lastSequence, 4)
        var event = sessionEnvelope(sequence: 5, version: 4)
        event.queue = .init()
        await transport.emit(event)
        _ = try await waitForSession(session) { $0.room?.lastSequence == 5 }
        let stillPending = await session.state
        XCTAssertEqual(stillPending.command?.status, .pending)
        event.sequence = 6
        event.stateVersion = 5
        await transport.emit(event)
        _ = try await waitForSession(session) { $0.command?.status == .accepted }
        let next = try await session.submit(sessionCommand())
        XCTAssertEqual(next.status, .submitted)
    }

    func testLostReplyManualRetryPreservesUncertaintyAndDoesNotReplay() async throws {
        let transport = SessionTestTransport([.some(.init()), .some(.init())])
        let session = try make(transport)
        _ = start(session)
        _ = try await waitForSession(session) { $0.connection == .ready }
        let id = try await submission(session)
        try await Task.sleep(for: .milliseconds(20))
        await transport.drop()
        let parked = try await waitForSession(session) { $0.connection == .waitingForRetry }
        XCTAssertEqual(parked.command?.requestID, id)
        XCTAssertEqual(parked.command?.status, .uncertain)
        let premature = await session.acknowledgeUncertain(requestID: id)
        XCTAssertFalse(premature)
        let active = await transport.active
        XCTAssertEqual(active, 0)
        try await Task.sleep(for: .milliseconds(50))
        let attempts = await transport.attempts
        XCTAssertEqual(attempts, 1)
        let retry = await session.retryConnection()
        let duplicate = await session.retryConnection()
        XCTAssertTrue(retry)
        XCTAssertFalse(duplicate)
        let recovered = try await waitForSession(session) { $0.connection == .ready && $0.retryRounds == 1 }
        XCTAssertEqual(recovered.command?.requestID, id)
        let blocked = try await session.submit(sessionCommand())
        XCTAssertEqual(blocked.status, .uncertain)
        let sent = await transport.sent
        XCTAssertEqual(
            sent.filter {
                if case .queue? = $0.payload { return true }
                return false
            }.count, 1)
        let stale = await session.acknowledgeUncertain(requestID: "wrong")
        XCTAssertFalse(stale)
        let reviewed = await session.acknowledgeUncertain(requestID: id)
        XCTAssertTrue(reviewed)
        let next = try await session.submit(sessionCommand())
        XCTAssertEqual(next.status, .submitted)
        XCTAssertNotEqual(next.requestID, id)
        let maximum = await transport.maximumActive
        XCTAssertEqual(maximum, 1)
    }

    func testKnownConfirmationRejectsRegressedRecovery() async throws {
        let transport = SessionTestTransport([.some(.init()), .some(.init(sequence: 5, version: 4))])
        let session = try make(transport, reconnects: 1)
        _ = start(session)
        _ = try await waitForSession(session) { $0.connection == .ready }
        let id = try await submission(session)
        var ack = sessionEnvelope(version: 5)
        ack.commandAccepted.requestID = id
        ack.commandAccepted.throughSequence = 6
        ack.commandAccepted.stateVersion = 5
        await transport.emit(ack)
        _ = try await waitForSession(session) { $0.latestPrivateEvent?.commandAccepted.requestID == id }
        await transport.drop()
        let failed = try await waitForSession(session) { $0.connection == .failed }
        XCTAssertEqual(failed.command?.status, .accepted)
        XCTAssertEqual(failed.command?.requestID, id)
        XCTAssertEqual(failed.room?.lastSequence, 4)
        let retry = await session.retryConnection()
        XCTAssertFalse(retry)
    }

    func testRejectionSignalsAndInvalidCommands() async throws {
        let transport = SessionTestTransport()
        let session = try make(transport)
        _ = start(session)
        _ = try await waitForSession(session) { $0.connection == .ready }
        var invalid = Appljamkit_V1_ClientEvent()
        invalid.heartbeat = .init()
        let bad = try await session.submit(invalid)
        XCTAssertEqual(bad.status, .invalid)
        invalid = sessionCommand()
        invalid.queue.item.trackID = String(repeating: "x", count: 70_000)
        let oversized = try await session.submit(invalid)
        XCTAssertEqual(oversized.status, .invalid)
        let id = try await submission(session)
        var rejected = sessionEnvelope()
        rejected.error.requestID = id
        rejected.error.code = "permission_denied"
        await transport.emit(rejected)
        let outcome = try await waitForSession(session) { $0.command?.status == .rejected }
        XCTAssertEqual(outcome.command?.errorCode, "permission_denied")
        var signal = Appljamkit_V1_ClientEvent()
        signal.readiness.ready = true
        signal.requestID = "must-clear"
        let sent = try await session.sendSignal(signal)
        XCTAssertTrue(sent)
        signal.clockID = "previous-clock"
        signal.roomSessionID = "session"
        let oldClock = try await session.sendSignal(signal)
        XCTAssertFalse(oldClock)
        signal.clockID = "clock"
        signal.roomSessionID = "previous-room-session"
        let oldRoom = try await session.sendSignal(signal)
        XCTAssertFalse(oldRoom)
        signal.roomSessionID = "session"
        let matched = try await session.sendSignal(signal)
        XCTAssertTrue(matched)
        let denied = try await session.sendSignal(sessionCommand())
        XCTAssertFalse(denied)
    }

    func testBlockedOutgoingIsBoundedAndHeartbeatEndsAttempt() async throws {
        let transport = SessionTestTransport(consumes: false)
        let clock = SessionTestClock()
        let config = try RoomSessionConfig(
            maxReconnects: 0, outgoingCapacity: 1, heartbeatMillis: 25, clockSampling: false)
        let session = try make(transport, clock: clock, config: config)
        _ = start(session)
        _ = try await waitForSession(session) { $0.connection == .ready }
        let result = try await session.submit(sessionCommand())
        XCTAssertEqual(result.status, .outgoingFull)
        let state = await session.state
        XCTAssertNil(state.command)
        clock.set(25_000_000)
        _ = try await waitForSession(session) { $0.connection == .waitingForRetry }
        let active = await transport.active
        XCTAssertEqual(active, 0)
    }

    func testRecoverySilenceCommandAndBackwardClockTimeouts() async throws {
        for mode in 0..<4 {
            let transport = SessionTestTransport([mode == 0 ? nil : .some(.init())])
            let clock = SessionTestClock()
            let config = try RoomSessionConfig(
                maxReconnects: 0, recoveryTimeoutMillis: mode == 0 ? 100 : 10000,
                silenceTimeoutMillis: mode == 1 ? 100 : 10000, commandTimeoutMillis: mode == 2 ? 100 : 10000,
                heartbeatMillis: 50)
            let session = try make(transport, clock: clock, config: config)
            let task = start(session)
            _ = try await waitForSession(session) { mode == 0 ? $0.connection == .recovering : $0.connection == .ready }
            if mode == 2 { _ = try await submission(session) }
            clock.set(mode == 3 ? -1 : 100_000_000)
            let ended = try await waitForSession(session) { $0.connection == .waitingForRetry }
            if mode == 2 { XCTAssertEqual(ended.command?.status, .uncertain) }
            await session.close()
            try await task.value
        }
    }

    func testTerminalStatusesNeverRetry() async throws {
        for code in [RPCError.Code.unauthenticated, .permissionDenied, .notFound, .failedPrecondition] {
            let transport = SessionTestTransport()
            let session = try make(transport, reconnects: 8)
            let task = start(session)
            _ = try await waitForSession(session) { $0.connection == .ready }
            await transport.drop(code)
            _ = try await waitForSession(session) { $0.connection == .failed }
            let retry = await session.retryConnection()
            XCTAssertFalse(retry)
            let attempts = await transport.attempts
            XCTAssertEqual(attempts, 1)
            await session.close()
            try await task.value
        }
    }

    func testAutomaticBudgetDoesNotResetAfterReadyAndRejectsStaleCallbacks() async throws {
        let transport = SessionTestTransport([.some(.init()), .some(.init())])
        let session = try make(transport, reconnects: 1)
        _ = start(session)
        _ = try await waitForSession(session) { $0.connection == .ready }
        await transport.drop()
        _ = try await waitForSession(session) { $0.connection == .ready && $0.reconnects == 1 }
        var stale = sessionEnvelope(sequence: 5, version: 4)
        stale.queue = .init()
        do {
            try await transport.stale(stale, attempt: 0)
            XCTFail("Stale callback accepted")
        } catch {}
        let current = await session.state
        XCTAssertEqual(current.room?.lastSequence, 4)
        XCTAssertEqual(current.connection, .ready)
        await transport.drop()
        _ = try await waitForSession(session) { $0.connection == .waitingForRetry }
        let attempts = await transport.attempts
        XCTAssertEqual(attempts, 2)
    }

    func testCloseBeforeRunAndCancellationWhileParked() async throws {
        let untouched = SessionTestTransport()
        let closed = try make(untouched)
        await closed.close()
        try await closed.run()
        let count = await untouched.attempts
        XCTAssertEqual(count, 0)
        let transport = SessionTestTransport()
        let session = try make(transport)
        let task = start(session)
        _ = try await waitForSession(session) { $0.connection == .ready }
        await transport.drop()
        _ = try await waitForSession(session) { $0.connection == .waitingForRetry }
        task.cancel()
        try await task.value
        let state = await session.state
        XCTAssertEqual(state.connection, .closed)
        let retry = await session.retryConnection()
        XCTAssertFalse(retry)
    }

    func testObserversAreBoundedAndKeepLatestState() async throws {
        let transport = SessionTestTransport()
        let session = try make(transport)
        _ = start(session)
        let stream = try await session.updates()
        var retained = [stream]
        for _ in 0..<7 { retained.append(try await session.updates()) }
        do {
            _ = try await session.updates()
            XCTFail("Observer bound ignored")
        } catch {}
        _ = try await waitForSession(session) { $0.connection == .ready }
        for sequence in 5...14 {
            var e = sessionEnvelope(sequence: UInt64(sequence), version: UInt64(sequence))
            e.queue = .init()
            await transport.emit(e)
        }
        _ = try await waitForSession(session) { $0.room?.lastSequence == 14 }
        var iterator = stream.makeAsyncIterator()
        let latest = await iterator.next()
        XCTAssertEqual(latest?.room?.lastSequence, 14)
        await session.close()
        let final = await iterator.next()
        XCTAssertEqual(final?.connection, .closed)
        XCTAssertEqual(retained.count, 8)
    }

    func testConfigurationAndRetryDelayBounds() throws {
        for value in [-1, 33] { XCTAssertThrowsError(try RoomSessionConfig(maxReconnects: value)) }
        XCTAssertThrowsError(try RoomSessionConfig(outgoingCapacity: 0))
        XCTAssertThrowsError(try RoomSessionConfig(silenceTimeoutMillis: 100, heartbeatMillis: 100))
        for value in [Int.min, 0, 1, 2, 32, Int.max] {
            let delay = roomRetryDelay(attempt: value)
            XCTAssertGreaterThanOrEqual(delay, .zero)
            XCTAssertLessThanOrEqual(delay, .seconds(2))
        }
    }

    func testConfirmationCannotRegressWhileWaitingForCatchup() async throws {
        for sequenceRegression in [true, false] {
            let transport = SessionTestTransport()
            let session = try make(transport)
            let task = start(session)
            _ = try await waitForSession(session) { $0.connection == .ready }
            let id = try await submission(session)
            var ack = sessionEnvelope(version: 5)
            ack.commandAccepted.requestID = id
            ack.commandAccepted.throughSequence = 6
            ack.commandAccepted.stateVersion = 5
            await transport.emit(ack)
            _ = try await waitForSession(session) { $0.latestPrivateEvent?.commandAccepted.requestID == id }
            ack.commandAccepted.throughSequence = sequenceRegression ? 5 : 6
            ack.commandAccepted.stateVersion = sequenceRegression ? 5 : 4
            ack.stateVersion = ack.commandAccepted.stateVersion
            await transport.emit(ack)
            let failed = try await waitForSession(session) { $0.connection == .failed }
            XCTAssertEqual(failed.command?.status, .accepted)
            await session.close()
            try await task.value
        }
    }

    func testConfirmationCannotBecomeARejectionDuringCatchup() async throws {
        let transport = SessionTestTransport()
        let session = try make(transport)
        _ = start(session)
        _ = try await waitForSession(session) { $0.connection == .ready }
        let id = try await submission(session)
        var ack = sessionEnvelope(version: 5)
        ack.commandAccepted.requestID = id
        ack.commandAccepted.throughSequence = 6
        ack.commandAccepted.stateVersion = 5
        await transport.emit(ack)
        _ = try await waitForSession(session) { $0.latestPrivateEvent?.commandAccepted.requestID == id }
        var reject = sessionEnvelope()
        reject.error.requestID = id
        reject.error.code = "STALE_STATE"
        await transport.emit(reject)
        let failed = try await waitForSession(session) { $0.connection == .failed }
        XCTAssertEqual(failed.command?.status, .accepted)
    }

    func testPayloadSizeIsCheckedAfterAddingEpochFields() async throws {
        let transport = SessionTestTransport([nil])
        let session = try make(transport)
        _ = start(session)
        _ = try await waitForSession(session) { $0.connection == .recovering }
        let clock = String(repeating: "c", count: 6000)
        let epoch = String(repeating: "s", count: 6000)
        var snapshot = sessionSnapshot()
        snapshot.clockID = clock
        snapshot.roomSessionID = epoch
        snapshot.snapshot.clockID = clock
        snapshot.snapshot.roomSessionID = epoch
        snapshot.snapshot.playback.clockID = clock
        snapshot.snapshot.playback.roomSessionID = epoch
        await transport.emit(snapshot)
        var complete = sessionBoundary()
        complete.clockID = clock
        complete.roomSessionID = epoch
        await transport.emit(complete)
        _ = try await waitForSession(session) { $0.connection == .ready }
        var request = sessionCommand()
        request.queue.item.trackID = String(repeating: "x", count: 56000)
        let result = try await session.submit(request)
        XCTAssertEqual(result.status, .invalid)
        let current = await session.state
        XCTAssertNil(current.command)
    }

    func testOwnedProtocolFailureRecoversEvenIfTransportWrapsIt() async throws {
        let transport = SessionTestTransport([.some(.init()), .some(.init())], wrapsErrors: true)
        let session = try make(transport, reconnects: 1)
        _ = start(session)
        _ = try await waitForSession(session) { $0.connection == .ready }
        var gap = sessionEnvelope(sequence: 6, version: 5)
        gap.queue = .init()
        await transport.emit(gap)
        let recovered = try await waitForSession(session) { $0.connection == .ready && $0.reconnects == 1 }
        XCTAssertEqual(recovered.room?.lastSequence, 4)
        let maximum = await transport.maximumActive
        XCTAssertEqual(maximum, 1)
    }
}
