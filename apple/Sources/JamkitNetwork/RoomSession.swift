import Foundation
import GRPCCore
import JamkitCore
import JamkitProtocol
import SwiftProtobuf

/// A connection attempt must end and join its callbacks when canceled. The
/// session owns retry policy and never reuses an attempt's outgoing stream.
public protocol RoomTransport: Sendable {
    func connect(
        outgoing: AsyncStream<Appljamkit_V1_ClientEvent>,
        receive: @Sendable @escaping (Appljamkit_V1_ServerEvent) async throws -> Void
    ) async throws
}

extension JamRPCClient: RoomTransport {
    public func connect(
        outgoing: AsyncStream<Appljamkit_V1_ClientEvent>,
        receive: @Sendable @escaping (Appljamkit_V1_ServerEvent) async throws -> Void
    ) async throws {
        try await connect(
            requestProducer: { writer in
                for await event in outgoing { try await writer.write(event) }
            },
            onResponse: { response in
                for try await event in response.messages { try await receive(event) }
            })
    }
}

public enum RoomConnection: Sendable {
    case idle, connecting, recovering, ready, reconnecting, waitingForRetry, closing, closed, ended, failed
}
public enum RoomFailure: Error, Sendable {
    case authentication, permission, roomUnavailable, protocolViolation, timeout, outgoingFull, transport, retryLimit
}
public enum CommandStatus: Sendable { case pending, accepted, rejected, uncertain }
public struct CommandOutcome: Sendable {
    public let requestID: String
    public let status: CommandStatus
    public let errorCode: String?
}
public enum SubmissionStatus: Sendable { case submitted, notReady, busy, uncertain, invalid, outgoingFull }
public struct CommandSubmission: Sendable {
    public let status: SubmissionStatus
    public let requestID: String?
}
public struct RoomDriftFeedback: Sendable {
    public let assessment: Appljamkit_V1_DriftAssessment
    public let receivedNanos: Int64
    public let clockID, roomSessionID: String
    public init(
        assessment: Appljamkit_V1_DriftAssessment, receivedNanos: Int64, clockID: String, roomSessionID: String
    ) {
        self.assessment = assessment
        self.receivedNanos = receivedNanos
        self.clockID = clockID
        self.roomSessionID = roomSessionID
    }
}
public struct RoomSessionState: Sendable {
    public var connection: RoomConnection = .idle
    public var room: Appljamkit_V1_RoomState?
    public var reconnects = 0
    public var retryRounds: UInt64 = 0
    public var failure: RoomFailure?
    public var command: CommandOutcome?
    public var latestPrivateEvent: Appljamkit_V1_ServerEvent?
    public var clock: ClockEstimate?
    public var clockSamples = 0
    public var clockRevision: UInt64 = 0
    public var driftFeedback: RoomDriftFeedback?
    public init() {}
}
public enum RoomSessionError: Error { case invalidConfiguration, alreadyRun, tooManyObservers }

public struct RoomSessionConfig: Sendable {
    public let maxReconnects, outgoingCapacity: Int
    public let recoveryTimeoutMillis, silenceTimeoutMillis, commandTimeoutMillis, heartbeatMillis: Int64
    public let clockSampling: Bool
    public init(
        maxReconnects: Int = 8, outgoingCapacity: Int = 32, recoveryTimeoutMillis: Int64 = 10_000,
        silenceTimeoutMillis: Int64 = 15_000, commandTimeoutMillis: Int64 = 10_000, heartbeatMillis: Int64 = 5_000,
        clockSampling: Bool = true
    ) throws {
        guard (0...32).contains(maxReconnects), (1...128).contains(outgoingCapacity),
            (100...60_000).contains(recoveryTimeoutMillis), (100...60_000).contains(silenceTimeoutMillis),
            (100...60_000).contains(commandTimeoutMillis), (25...30_000).contains(heartbeatMillis),
            heartbeatMillis < silenceTimeoutMillis
        else { throw RoomSessionError.invalidConfiguration }
        self.maxReconnects = maxReconnects
        self.outgoingCapacity = outgoingCapacity
        self.recoveryTimeoutMillis = recoveryTimeoutMillis
        self.silenceTimeoutMillis = silenceTimeoutMillis
        self.commandTimeoutMillis = commandTimeoutMillis
        self.heartbeatMillis = heartbeatMillis
        self.clockSampling = clockSampling
    }
}

private struct SessionEnded: Error {}

/// Single use. Await run() in an owner task; close() cancels and joins its work.
/// Ready establishes room control recovery, not audio timing or authorization.
public actor RoomSession {
    public private(set) var state = RoomSessionState() {
        didSet { for observer in observers.values { observer.yield(state) } }
    }
    private let transport: any RoomTransport
    private let roomID, participantID: String
    private let config: RoomSessionConfig
    private let now: @Sendable () -> Int64
    private let retryDelay: @Sendable (Int) -> Duration
    private var observers: [UUID: AsyncStream<RoomSessionState>.Continuation] = [:]
    private var started = false
    private var stopped = false
    private var finished = false
    private var worker: Task<Void, Never>?
    private var retryWait: CheckedContinuation<Void, Never>?
    private var retryRequested = false
    private var attemptID: UUID?
    private var outgoing: AsyncStream<Appljamkit_V1_ClientEvent>.Continuation?
    private var replica: RoomReplica?
    private var attemptFailure: RoomFailure?
    private var began: Int64 = 0
    private var lastEvent: Int64 = 0
    private var lastHeartbeat: Int64 = 0
    private var lastProbe: Int64 = 0
    private var lastClockUpdate: Int64 = 0
    private var lastInstant: Int64?
    private var clockWindow = ClockWindow()
    private struct Pending {
        let id: String
        let sentAt: Int64
        let sequence, version: UInt64
        var accepted: Appljamkit_V1_CommandAccepted?
    }
    private struct Floor {
        let clock, session: String
        let sequence, version: UInt64
    }
    private var pending: Pending?
    private var confirmed: Floor?

    public init(
        transport: any RoomTransport, roomID: String, participantID: String,
        configuration: RoomSessionConfig? = nil, nowNanos: (@Sendable () -> Int64)? = nil,
        retryDelay: @escaping @Sendable (Int) -> Duration = roomRetryDelay
    ) throws {
        guard (1...128).contains(roomID.utf8.count), (1...128).contains(participantID.utf8.count)
        else { throw RoomSessionError.invalidConfiguration }
        self.transport = transport
        self.roomID = roomID
        self.participantID = participantID
        self.config = try configuration ?? RoomSessionConfig()
        let clock = ElapsedClock()
        self.now = nowNanos ?? { clock.nanos() }
        self.retryDelay = retryDelay
    }

    public func updates() throws -> AsyncStream<RoomSessionState> {
        guard finished || observers.count < 8 else { throw RoomSessionError.tooManyObservers }
        let (stream, continuation) = AsyncStream<RoomSessionState>.makeStream(bufferingPolicy: .bufferingNewest(1))
        continuation.yield(state)
        if finished {
            continuation.finish()
            return stream
        }
        let id = UUID()
        continuation.onTermination = { [weak self] _ in Task { await self?.removeObserver(id) } }
        observers[id] = continuation
        return stream
    }
    private func removeObserver(_ id: UUID) { observers.removeValue(forKey: id) }

    public func run() async throws {
        guard !started else { throw RoomSessionError.alreadyRun }
        started = true
        let work = Task { await self.connectLoop() }
        worker = work
        await withTaskCancellationHandler {
            await work.value
        } onCancel: {
            work.cancel()
        }
        worker = nil
        finish()
    }

    public func close() async {
        stopped = true
        let work = worker
        work?.cancel()
        wakeRetry()
        outgoing?.finish()
        outgoing = nil
        var next = state
        if ![.ended, .failed].contains(next.connection) { next.connection = .closing }
        next.clock = nil
        next.clockSamples = 0
        next.driftFeedback = nil
        state = next
        await work?.value
        finish()
    }

    public func retryConnection() -> Bool {
        guard !stopped, worker?.isCancelled != true, state.connection == .waitingForRetry else { return false }
        state.connection = .reconnecting
        state.failure = nil
        if state.retryRounds < .max { state.retryRounds += 1 }
        retryRequested = true
        wakeRetry()
        return true
    }

    public func submit(_ command: Appljamkit_V1_ClientEvent) throws -> CommandSubmission {
        guard !stopped, worker?.isCancelled != true, state.connection == .ready, outgoing != nil, let replica,
            let room = replica.room
        else { return .init(status: .notReady, requestID: nil) }
        if state.command?.status == .uncertain { return .init(status: .uncertain, requestID: nil) }
        if pending != nil { return .init(status: .busy, requestID: nil) }
        switch command.payload {
        case .play?, .queue?, .pause?, .seek?, .hostTransfer?, .permissionChange?, .removeParticipant?, .endRoom?: break
        default: return .init(status: .invalid, requestID: nil)
        }
        guard try validSize(command, maximum: 60 * 1024) else { return .init(status: .invalid, requestID: nil) }
        var stamped = command
        stamped.requestID = UUID().uuidString
        stamped = try replica.stamp(stamped)
        guard try validSize(stamped, maximum: WireLimits.maximumMessageBytes) else {
            return .init(status: .invalid, requestID: nil)
        }
        let instant: Int64
        do { instant = try readInstant() } catch {
            failAttempt(.timeout)
            throw error
        }
        guard enqueue(stamped) else { return .init(status: .outgoingFull, requestID: nil) }
        pending = Pending(
            id: stamped.requestID, sentAt: instant, sequence: room.lastSequence, version: room.stateVersion)
        state.command = .init(requestID: stamped.requestID, status: .pending, errorCode: nil)
        return .init(status: .submitted, requestID: stamped.requestID)
    }

    public func acknowledgeUncertain(requestID: String) -> Bool {
        guard !stopped, worker?.isCancelled != true, state.connection == .ready,
            state.command?.status == .uncertain, state.command?.requestID == requestID
        else { return false }
        state.command = nil
        return true
    }

    public func sendSignal(_ event: Appljamkit_V1_ClientEvent) throws -> Bool {
        guard !stopped, worker?.isCancelled != true, state.connection == .ready, let replica, outgoing != nil else {
            return false
        }
        switch event.payload {
        case .clockProbe? where config.clockSampling: return false
        case .clockProbe?, .readiness?, .drift?: break
        default: return false
        }
        // A provider may suspend while the session recovers into a new epoch.
        // Never restamp an explicitly fenced signal into that new room.
        guard let room = replica.room,
            event.clockID.isEmpty || event.clockID == room.clockID,
            event.roomSessionID.isEmpty || event.roomSessionID == room.roomSessionID
        else { return false }
        guard try validSize(event, maximum: 60 * 1024) else { return false }
        var stamped = event
        stamped.requestID = ""
        stamped = try replica.stamp(stamped)
        guard try validSize(stamped, maximum: WireLimits.maximumMessageBytes) else { return false }
        return enqueue(stamped)
    }

    /// Invalidate timing after an output-route or lifecycle change. The next
    /// poll starts a new calibration; old replies cannot seed the new window.
    @discardableResult
    public func resampleClock() -> Bool {
        guard config.clockSampling, !stopped, worker?.isCancelled != true,
            state.connection == .ready, state.clockRevision != .max
        else { return false }
        clockWindow.reset(clockID: state.room?.clockID ?? "")
        var next = state
        next.clock = nil
        next.clockSamples = 0
        next.driftFeedback = nil
        next.clockRevision += 1
        state = next
        return true
    }

    private func validSize(_ event: Appljamkit_V1_ClientEvent, maximum: Int) throws -> Bool {
        let bytes: [UInt8] = try event.serializedBytes()
        return bytes.count <= maximum
    }
    private func enqueue(_ event: Appljamkit_V1_ClientEvent) -> Bool {
        guard let outgoing else { return false }
        if case .enqueued = outgoing.yield(event) { return true }
        return false
    }

    private func connectLoop() async {
        var round = 0
        var total = 0
        while !stopped && !Task.isCancelled {
            state.connection = total == 0 ? .connecting : .reconnecting
            state.reconnects = total
            do {
                if round > 0 { try await Task.sleep(for: min(.seconds(2), max(.zero, retryDelay(round)))) }
                try Task.checkCancellation()
                try await attempt()
                return
            } catch {
                if stopped || Task.isCancelled || state.connection == .ended { return }
                let failure = attemptFailure ?? classify(error)
                var next = state
                next.command = takeAbandonedCommand()
                next.connection = .reconnecting
                next.failure = failure
                next.latestPrivateEvent = nil
                next.clock = nil
                next.clockSamples = 0
                next.driftFeedback = nil
                state = next
                if !retryable(error, failure: failure) {
                    state.connection = .failed
                    return
                }
                if round >= config.maxReconnects {
                    let resumable = [.transport, .timeout, .outgoingFull].contains(failure)
                    state.connection = resumable ? .waitingForRetry : .failed
                    state.failure = .retryLimit
                    if !resumable { return }
                    await waitForRetry()
                    round = 0
                } else {
                    round += 1
                }
                if total < .max { total += 1 }
            }
        }
    }

    private func attempt() async throws {
        let id = UUID()
        attemptID = id
        attemptFailure = nil
        let (stream, continuation) = AsyncStream<Appljamkit_V1_ClientEvent>.makeStream(
            bufferingPolicy: .bufferingOldest(config.outgoingCapacity))
        outgoing = continuation
        defer {
            continuation.finish()
            outgoing = nil
            attemptID = nil
        }
        replica = RoomReplica(roomID: roomID)
        began = try readInstant()
        lastEvent = began
        lastHeartbeat = began
        lastProbe = began
        lastClockUpdate = began
        clockWindow.reset(clockID: "")
        guard state.clockRevision != .max else { throw RoomProtocolError.invalidRecovery }
        var hello = Appljamkit_V1_ClientEvent()
        hello.hello.roomID = roomID
        hello.hello.participantID = participantID
        hello.hello.useElapsedTime = true
        hello.hello.commandResults = true
        hello.hello.lastSeenSequence = state.room?.lastSequence ?? 0
        hello.hello.knownClockID = state.room?.clockID ?? ""
        hello.hello.knownRoomSessionID = state.room?.roomSessionID ?? ""
        guard enqueue(hello) else { throw RoomFailure.outgoingFull }
        var next = state
        next.connection = .recovering
        next.failure = nil
        next.latestPrivateEvent = nil
        next.clock = nil
        next.clockSamples = 0
        next.driftFeedback = nil
        next.clockRevision += 1
        state = next
        let transport = self.transport
        try await withThrowingTaskGroup(of: Void.self) { group in
            group.addTask {
                try await transport.connect(outgoing: stream) { event in try await self.receive(event, attempt: id) }
                throw RoomFailure.transport
            }
            group.addTask {
                while !Task.isCancelled {
                    try await Task.sleep(for: .milliseconds(25))
                    try await self.poll(attempt: id)
                }
            }
            defer { group.cancelAll() }
            _ = try await group.next()
        }
    }

    private func poll(attempt id: UUID) throws {
        guard attemptID == id, outgoing != nil, !stopped else { throw CancellationError() }
        do {
            let instant = try readInstant()
            if try elapsed(instant, since: lastEvent) >= config.silenceTimeoutMillis * 1_000_000
                || (replica?.recovering == true
                    && elapsed(instant, since: began) >= config.recoveryTimeoutMillis * 1_000_000)
                || (pending != nil
                    && elapsed(instant, since: pending!.sentAt) >= config.commandTimeoutMillis * 1_000_000)
            {
                throw RoomFailure.timeout
            }
            if replica?.recovering == false, replica?.ended == false,
                try elapsed(instant, since: lastHeartbeat) >= config.heartbeatMillis * 1_000_000
            {
                var heartbeat = Appljamkit_V1_ClientEvent()
                heartbeat.heartbeat = .init()
                guard let replica, enqueue(try replica.stamp(heartbeat)) else { throw RoomFailure.outgoingFull }
                lastHeartbeat = instant
            }
            if config.clockSampling, replica?.recovering == false, replica?.ended == false {
                if try clockWindow.canProbe(at: instant),
                    try clockWindow.freshCount(at: instant) < 5 || elapsed(instant, since: lastProbe) >= 1_000_000_000
                {
                    try sendClockProbe(at: instant)
                }
                if try elapsed(instant, since: lastClockUpdate) >= 250_000_000 {
                    var next = state
                    next.clock = try clockWindow.estimate(at: instant)
                    next.clockSamples = try clockWindow.freshCount(at: instant)
                    state = next
                    lastClockUpdate = instant
                }
            }
        } catch {
            failAttempt((error as? RoomFailure) ?? (error is ClockWindowError ? .protocolViolation : .timeout))
            throw error
        }
    }

    private func elapsed(_ now: Int64, since then: Int64) throws -> Int64 {
        let (difference, overflow) = now.subtractingReportingOverflow(then)
        guard now >= 0, now >= then, !overflow else { throw RoomFailure.timeout }
        return difference
    }

    private func readInstant() throws -> Int64 {
        let instant = now()
        _ = try elapsed(instant, since: lastInstant ?? 0)
        lastInstant = instant
        return instant
    }

    private func receive(_ event: Appljamkit_V1_ServerEvent, attempt id: UUID) throws {
        guard attemptID == id, outgoing != nil, !stopped, !Task.isCancelled else { throw CancellationError() }
        do {
            guard var binding = replica else { throw RoomProtocolError.invalidRecovery }
            if case .snapshot(let snapshot)? = event.payload { try validateFloor(snapshot) }
            guard try binding.apply(event) else { return }
            let instant = try readInstant()
            _ = try elapsed(instant, since: lastEvent)
            if case .snapshot? = event.payload { clockWindow.reset(clockID: event.clockID) }
            if config.clockSampling, case .clockReply(let reply)? = event.payload {
                _ = try clockWindow.accept(clockID: event.clockID, reply: reply, received: instant)
            }
            var next = state
            next.room = binding.room
            next.connection = binding.ended ? .ended : binding.recovering ? .recovering : .ready
            next.failure = nil
            if event.sequence == 0 { next.latestPrivateEvent = event }
            if case .driftAssessment(let assessment)? = event.payload {
                next.driftFeedback = RoomDriftFeedback(
                    assessment: assessment, receivedNanos: instant,
                    clockID: event.clockID, roomSessionID: event.roomSessionID)
            }
            var current = pending
            if case .error(let rejection)? = event.payload, let p = current, rejection.requestID == p.id {
                guard p.accepted == nil else { throw RoomProtocolError.invalidRecovery }
                next.command = .init(requestID: p.id, status: .rejected, errorCode: rejection.code)
                current = nil
            }
            if case .commandAccepted(let ack)? = event.payload, var p = current, ack.requestID == p.id {
                guard ack.throughSequence >= p.sequence, ack.stateVersion >= p.version else {
                    throw RoomProtocolError.invalidRecovery
                }
                if let known = p.accepted {
                    guard ack.throughSequence >= known.throughSequence, ack.stateVersion >= known.stateVersion
                    else { throw RoomProtocolError.invalidRecovery }
                }
                p.accepted = ack
                current = p
                confirmed = Floor(
                    clock: event.clockID, session: event.roomSessionID, sequence: ack.throughSequence,
                    version: ack.stateVersion)
            }
            if let p = current, let ack = p.accepted, let room = binding.room,
                room.lastSequence >= ack.throughSequence, room.stateVersion >= ack.stateVersion
            {
                next.command = .init(requestID: p.id, status: .accepted, errorCode: nil)
                current = nil
            }
            replica = binding
            pending = current
            lastEvent = instant
            if config.clockSampling, !binding.recovering, !binding.ended {
                next.clock = try clockWindow.estimate(at: instant)
                next.clockSamples = try clockWindow.freshCount(at: instant)
                if next.clockSamples < 5, try clockWindow.canProbe(at: instant) {
                    try sendClockProbe(at: instant)
                }
            }
            if binding.ended {
                next.clock = nil
                next.clockSamples = 0
                next.driftFeedback = nil
            }
            state = next
        } catch {
            failAttempt((error as? RoomFailure) ?? .protocolViolation)
            throw error
        }
        if state.connection == .ended { throw SessionEnded() }
    }

    private func sendClockProbe(at instant: Int64) throws {
        let ticket = try clockWindow.begin(at: instant)
        var event = Appljamkit_V1_ClientEvent()
        event.clockProbe.probeID = ticket.id
        event.clockProbe.clientSendElapsedNanos = ticket.sentNanos
        guard let replica else { throw RoomProtocolError.notReady }
        let stamped = try replica.stamp(event)
        guard try validSize(stamped, maximum: WireLimits.maximumMessageBytes) else {
            throw RoomProtocolError.invalidRecovery
        }
        guard enqueue(stamped) else { throw RoomFailure.outgoingFull }
        lastProbe = instant
    }

    private func validateFloor(_ snapshot: Appljamkit_V1_RoomState) throws {
        if let previous = state.room, snapshot.clockID == previous.clockID,
            snapshot.roomSessionID == previous.roomSessionID,
            snapshot.lastSequence < previous.lastSequence || snapshot.stateVersion < previous.stateVersion
        {
            throw RoomProtocolError.invalidRecovery
        }
        if let floor = confirmed, snapshot.clockID == floor.clock, snapshot.roomSessionID == floor.session,
            snapshot.lastSequence < floor.sequence || snapshot.stateVersion < floor.version
        {
            throw RoomProtocolError.invalidRecovery
        }
    }
    private func takeAbandonedCommand() -> CommandOutcome? {
        defer { pending = nil }
        if let pending {
            return .init(
                requestID: pending.id, status: pending.accepted == nil ? .uncertain : .accepted, errorCode: nil)
        }
        return state.command
    }
    private func failAttempt(_ failure: RoomFailure) {
        attemptFailure = failure
        outgoing?.finish()
        outgoing = nil
        var next = state
        next.command = takeAbandonedCommand()
        next.connection = .reconnecting
        next.failure = failure
        next.latestPrivateEvent = nil
        next.clock = nil
        next.clockSamples = 0
        next.driftFeedback = nil
        state = next
    }
    private func classify(_ error: any Error) -> RoomFailure {
        if error is RoomProtocolError { return .protocolViolation }
        if let failure = error as? RoomFailure { return failure }
        switch (error as? RPCError)?.code {
        case .unauthenticated: return .authentication
        case .permissionDenied: return .permission
        case .notFound, .failedPrecondition: return .roomUnavailable
        case .deadlineExceeded: return .timeout
        case .internalError, .dataLoss, .invalidArgument: return .protocolViolation
        default: return .transport
        }
    }
    private func retryable(_ error: any Error, failure: RoomFailure) -> Bool {
        if [.authentication, .permission, .roomUnavailable].contains(failure) { return false }
        if attemptFailure != nil { return true }
        if error is RoomProtocolError || error is RoomFailure { return true }
        guard let error = error as? RPCError else { return false }
        return [.unavailable, .deadlineExceeded, .resourceExhausted].contains(error.code)
    }
    private func waitForRetry() async {
        await withTaskCancellationHandler {
            await withCheckedContinuation { continuation in
                if stopped || Task.isCancelled || retryRequested {
                    retryRequested = false
                    continuation.resume()
                } else {
                    retryWait = continuation
                }
            }
        } onCancel: {
            Task { await self.wakeRetry() }
        }
        retryRequested = false
    }
    private func wakeRetry() {
        let wait = retryWait
        retryWait = nil
        wait?.resume()
    }
    private func finish() {
        finished = true
        outgoing?.finish()
        outgoing = nil
        attemptID = nil
        var next = state
        next.command = takeAbandonedCommand()
        next.clock = nil
        next.clockSamples = 0
        next.driftFeedback = nil
        if ![.ended, .failed].contains(next.connection) { next.connection = .closed }
        state = next
        for observer in observers.values { observer.finish() }
        observers.removeAll()
    }
}

public func roomRetryDelay(attempt: Int) -> Duration {
    let shift = min(5, max(1, attempt) - 1)
    let cap = min(2_000, 100 << shift)
    return .milliseconds(Int64.random(in: Int64(cap / 2)...Int64(cap)))
}
