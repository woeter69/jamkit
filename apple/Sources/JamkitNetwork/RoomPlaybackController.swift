import Foundation
import JamkitCore
import JamkitProtocol

public protocol RoomPlaybackConnection: Sendable {
    func updates() async throws -> AsyncStream<RoomSessionState>
    func sendSignal(_ event: Appljamkit_V1_ClientEvent) async throws -> Bool
    func resamplePlaybackClock() async -> UInt64?
}
extension RoomSession: RoomPlaybackConnection {
    public func resamplePlaybackClock() -> UInt64? {
        guard resampleClock() else { return nil }
        return state.clockRevision
    }
}

public enum SyncPlaybackPhase: Sendable {
    case disconnected, background, suspended, idle, preparing, waitingForClock, waitingForSchedule, armed, playing,
        paused, ended,
        failed, closed
}
public enum SyncPlaybackFailure: Error, Sendable {
    case unsupportedTrack, unsupportedCapability, preparation, provider, timing, signalQueue
}
public struct SyncPlaybackState: Sendable {
    public var phase: SyncPlaybackPhase = .disconnected
    public var generation: UInt64 = 0
    public var failure: SyncPlaybackFailure?
    public var preparationMillis: Int64 = 0
    public var corrections: UInt64 = 0
    public init() {}
}
public enum RoomPlaybackError: Error { case invalidConfiguration, alreadyRun, tooManyObservers }

/// Single use. Await run() and close() before reusing the exclusively owned
/// provider. The caller retains ownership of the session and RPC client.
@MainActor
public final class RoomPlaybackController {
    public private(set) var state = SyncPlaybackState() {
        didSet { for observer in observers.values { observer.yield(state) } }
    }
    private let connection: any RoomPlaybackConnection
    package let provider: any AudioProvider
    private let now: @Sendable () -> Int64
    private let maximumUncertainty: Int64
    private let preparationTimeout: Duration
    private var observers: [UUID: AsyncStream<SyncPlaybackState>.Continuation] = [:]
    private var started = false
    private var stopped = false
    private var finished = false
    private var foreground = true
    private var outputHeld = false
    private var holdRevision = UUID()
    private var timingChanges = 0
    private var requiredClockRevision: UInt64?
    private var clockResetExhausted = false
    private var localRevision = UUID()
    private var latest = RoomSessionState()
    private var worker: Task<Void, Never>?
    private var operation: Task<Void, Never>?
    private var desired: Desired?
    private var desiredID = UUID()
    private var activeID: UUID?
    private var prepared: Identity?
    private var lastInstant: Int64?

    private struct Identity: Equatable {
        let clock, session, track, provider: String
        let generation: UInt64
        let duration: Int64
    }
    private enum Mode: Equatable { case active, paused, ended, idle }
    private struct Desired: Equatable {
        let connection: RoomConnection
        let foreground, outputHeld, timingBlocked, clockResetExhausted: Bool
        let identity: Identity?
        let mode: Mode
        let clockRevision: UInt64
        let localRevision: UUID
    }

    public init(
        connection: any RoomPlaybackConnection, provider: any AudioProvider,
        nowNanos: @escaping @Sendable () -> Int64, maximumUncertaintyNanos: Int64 = 50_000_000,
        preparationTimeout: Duration = .seconds(10)
    ) throws {
        guard (1...100_000_000).contains(maximumUncertaintyNanos),
            preparationTimeout >= .milliseconds(1), preparationTimeout <= .seconds(10)
        else { throw RoomPlaybackError.invalidConfiguration }
        self.connection = connection
        self.provider = provider
        self.now = nowNanos
        self.maximumUncertainty = maximumUncertaintyNanos
        self.preparationTimeout = preparationTimeout
    }

    public func updates() throws -> AsyncStream<SyncPlaybackState> {
        guard finished || observers.count < 8 else { throw RoomPlaybackError.tooManyObservers }
        let (stream, continuation) = AsyncStream<SyncPlaybackState>.makeStream(bufferingPolicy: .bufferingNewest(1))
        continuation.yield(state)
        if finished {
            continuation.finish()
            return stream
        }
        let id = UUID()
        continuation.onTermination = { [weak self] _ in Task { @MainActor in self?.observers.removeValue(forKey: id) } }
        observers[id] = continuation
        return stream
    }

    public func run() async throws {
        guard !started else { throw RoomPlaybackError.alreadyRun }
        started = true
        let work = Task { await self.consume() }
        worker = work
        await withTaskCancellationHandler {
            await work.value
        } onCancel: {
            work.cancel()
        }
        worker = nil
        await finish()
    }
    public func close() async {
        stopped = true
        provider.pause()
        operation?.cancel()
        let work = worker
        work?.cancel()
        await work?.value
        await finish()
    }
    public func setForeground(_ value: Bool) async {
        guard !stopped, foreground != value else { return }
        foreground = value
        await invalidateTiming()
    }
    /// Explicit local catchup/retry; never issues a room Play command.
    public func resume() async { await invalidateTiming() }
    public func networkChanged() async { await invalidateTiming() }
    /// A native callback can stop output before it schedules any asynchronous
    /// clock work. The environment owner must use resumeAfterEnvironmentChange
    /// to release this hold; ordinary resume/network hints cannot bypass it.
    public func holdOutput(foreground value: Bool? = nil) {
        guard !stopped else { return }
        if let value { foreground = value }
        outputHeld = true
        holdRevision = UUID()
        localRevision = UUID()
        reconcile()
    }
    @discardableResult
    public func resumeAfterEnvironmentChange() async -> Bool {
        guard !stopped, !Task.isCancelled else { return false }
        let ticket = holdRevision
        await invalidateTiming()
        guard !stopped, !Task.isCancelled, holdRevision == ticket, !clockResetExhausted else { return false }
        outputHeld = false
        localRevision = UUID()
        reconcile()
        return true
    }
    private func invalidateTiming() async {
        guard !stopped else { return }
        timingChanges += 1
        let baseline = latest.clockRevision
        localRevision = UUID()
        reconcile()  // Synchronously pauses/cancels output before awaiting RPC work.
        let resetRevision = await connection.resamplePlaybackClock()
        if resetRevision == nil, baseline == .max { clockResetExhausted = true }
        let required = resetRevision ?? (baseline == .max ? .max : baseline + 1)
        requiredClockRevision = max(requiredClockRevision ?? 0, required)
        if latest.clockRevision >= requiredClockRevision! { requiredClockRevision = nil }
        timingChanges -= 1
        reconcile()
    }

    private func consume() async {
        guard !stopped, !Task.isCancelled else { return }
        do {
            let stream = try await connection.updates()
            for await value in stream {
                guard !stopped, !Task.isCancelled else { break }
                latest = value
                if value.clockRevision == .max { clockResetExhausted = true }
                if let requiredClockRevision, value.clockRevision >= requiredClockRevision {
                    self.requiredClockRevision = nil
                }
                reconcile()
            }
        } catch {
            if !stopped, !Task.isCancelled { state.failure = .signalQueue }
        }
        // Stop output before joining a potentially suspended preparation.
        stopped = true
        provider.pause()
        operation?.cancel()
    }

    private func target() -> Desired {
        let room = latest.room
        let playback = room?.playback
        let identity: Identity?
        if let room, let playback, !playback.trackID.isEmpty {
            identity = Identity(
                clock: room.clockID, session: room.roomSessionID, track: playback.trackID, provider: playback.provider,
                generation: playback.generation, duration: playback.durationMillis)
        } else {
            identity = nil
        }
        let mode: Mode
        switch playback?.status {
        case .preparing?, .scheduled?, .playing?: mode = .active
        case .paused?: mode = .paused
        case .ended?: mode = .ended
        default: mode = .idle
        }
        return Desired(
            connection: latest.connection, foreground: foreground, outputHeld: outputHeld,
            timingBlocked: timingChanges > 0 || requiredClockRevision != nil,
            clockResetExhausted: clockResetExhausted,
            identity: identity, mode: mode, clockRevision: latest.clockRevision, localRevision: localRevision)
    }
    private func reconcile() {
        guard !stopped else { return }
        let next = target()
        guard next != desired else { return }
        desired = next
        desiredID = UUID()
        provider.pause()
        operation?.cancel()
        if operation == nil { startOperation() }
    }
    private func startOperation() {
        guard !stopped, let desired else { return }
        let id = desiredID
        activeID = id
        operation = Task {
            do { try await self.apply(desired, id: id) } catch {
                if self.isCurrent(id), !Task.isCancelled {
                    self.provider.pause()
                    self.state.phase = .failed
                    self.state.failure = (error as? SyncPlaybackFailure) ?? .provider
                }
            }
            // New preparation cannot overlap its canceled predecessor.
            self.operation = nil
            if !self.stopped, self.activeID != self.desiredID { self.startOperation() }
        }
    }
    private func isCurrent(_ id: UUID) -> Bool { !stopped && !Task.isCancelled && desiredID == id }
    private func check(_ id: UUID) throws {
        guard isCurrent(id) else { throw CancellationError() }
    }
    private func readInstant() throws -> Int64 {
        let value = now()
        guard value >= 0, value >= (lastInstant ?? 0) else { throw SyncPlaybackFailure.timing }
        lastInstant = value
        return value
    }
    private func usableClock(at instant: Int64) -> ClockEstimate? {
        guard let estimate = latest.clock, latest.clockSamples >= 5, estimate.fresh(at: instant),
            let uncertainty = try? estimate.uncertainty(at: instant), uncertainty <= maximumUncertainty
        else { return nil }
        return estimate
    }
    private func playback(_ identity: Identity) throws -> Appljamkit_V1_PlaybackState {
        guard let room = latest.room, room.clockID == identity.clock, room.roomSessionID == identity.session,
            room.playback.clockID == identity.clock, room.playback.roomSessionID == identity.session,
            room.playback.generation == identity.generation, room.playback.trackID == identity.track,
            room.playback.provider == identity.provider, room.playback.durationMillis == identity.duration
        else { throw SyncPlaybackFailure.timing }
        return room.playback
    }
    private func apply(_ target: Desired, id: UUID) async throws {
        try check(id)
        state.generation = target.identity?.generation ?? 0
        state.failure = nil
        if !target.foreground {
            state.phase = .background
            return
        }
        if target.clockResetExhausted { throw SyncPlaybackFailure.timing }
        if target.outputHeld {
            state.phase = .suspended
            return
        }
        if target.connection != .ready {
            state.phase = target.connection == .ended ? .ended : .disconnected
            return
        }
        if target.timingBlocked {
            state.phase = .waitingForClock
            return
        }
        guard let identity = target.identity, target.mode != .idle else {
            state.phase = .idle
            return
        }
        if target.mode == .ended {
            if prepared == identity, provider.capabilities.seeking, let track = provider.state.track {
                try provider.seek(positionMillis: track.durationMillis)
            }
            state.phase = .ended
            return
        }
        guard identity.provider == "demo" else { throw SyncPlaybackFailure.unsupportedTrack }
        let track: AudioTrack
        do { track = try provider.resolve(identity.track) } catch { throw SyncPlaybackFailure.unsupportedTrack }
        guard track.id == identity.track, track.provider == "demo", (1...86_400_000).contains(track.durationMillis),
            identity.duration == 0 || identity.duration == track.durationMillis
        else { throw SyncPlaybackFailure.unsupportedTrack }
        guard provider.capabilities.seeking, provider.capabilities.bestEffortDeadline
        else { throw SyncPlaybackFailure.unsupportedCapability }
        let current = provider.state
        if prepared != identity || current.track != track
            || ![.ready, .paused, .playing, .ended].contains(current.status)
        {
            prepared = nil
            state.phase = .preparing
            let began = try readInstant()
            do { try await prepare(track.id) } catch is CancellationError { throw CancellationError() } catch {
                throw SyncPlaybackFailure.preparation
            }
            try check(id)
            guard provider.state.track == track, [.ready, .paused].contains(provider.state.status)
            else { throw SyncPlaybackFailure.preparation }
            state.preparationMillis = (try readInstant() - began) / 1_000_000
            prepared = identity
        }
        try check(id)
        if target.mode == .paused {
            let remote = try playback(identity)
            guard (0...track.durationMillis).contains(remote.positionMillis) else { throw SyncPlaybackFailure.timing }
            try provider.seek(positionMillis: remote.positionMillis)
            state.phase = .paused
            return
        }
        state.phase = .waitingForClock
        while usableClock(at: try readInstant()) == nil {
            try check(id)
            try await Task.sleep(for: .milliseconds(25))
        }
        try check(id)
        if try playback(identity).status == .preparing {
            var event = Appljamkit_V1_ClientEvent()
            event.clockID = identity.clock
            event.roomSessionID = identity.session
            event.readiness.generation = identity.generation
            event.readiness.ready = true
            event.readiness.preparationMillis = state.preparationMillis
            guard try await connection.sendSignal(event) else { throw SyncPlaybackFailure.signalQueue }
            try check(id)
        }
        state.phase = .waitingForSchedule
        while ![.scheduled, .playing].contains(try playback(identity).status) {
            try check(id)
            try await Task.sleep(for: .milliseconds(25))
        }
        try await play(identity, track: track, id: id)
    }
    private func prepare(_ track: String) async throws {
        let provider = self.provider
        let timeout = preparationTimeout
        try await withThrowingTaskGroup(of: Void.self) { group in
            group.addTask { try await provider.prepare(track) }
            group.addTask {
                try await Task.sleep(for: timeout)
                throw SyncPlaybackFailure.preparation
            }
            defer { group.cancelAll() }
            _ = try await group.next()
        }
    }
    private func play(_ identity: Identity, track: AudioTrack, id: UUID) async throws {
        var armed = false
        var lastReport: Int64?
        var lastObservation: Int64?
        var lastFeedback: FeedbackKey?
        var lastSeek: Int64?
        while true {
            try check(id)
            let instant = try readInstant()
            guard let estimate = usableClock(at: instant) else {
                provider.pause()
                armed = false
                state.phase = .waitingForClock
                try await Task.sleep(for: .milliseconds(25))
                continue
            }
            let remote = try playback(identity)
            guard [.scheduled, .playing].contains(remote.status) else { throw SyncPlaybackFailure.timing }
            if !armed {
                let deadline =
                    try remote.status == .scheduled
                    ? estimate.localTime(server: remote.scheduledStartElapsedNanos) : instant
                guard deadline <= instant || deadline - instant <= 30_000_000_000
                else { throw SyncPlaybackFailure.timing }
                if deadline > instant,
                    try !estimate.fresh(at: deadline)
                        || estimate.uncertainty(at: deadline) > maximumUncertainty
                {
                    state.phase = .waitingForClock
                    try await Task.sleep(for: .milliseconds(25))
                    continue
                }
                let position =
                    try deadline > instant
                    ? remote.positionMillis
                    : PlaybackTimeline.position(
                        remote, serverNow: estimate.serverTime(local: instant), durationMillis: track.durationMillis)
                guard (0...track.durationMillis).contains(position) else { throw SyncPlaybackFailure.timing }
                try check(id)
                try provider.playAt(elapsedNanos: max(instant, deadline), positionMillis: position)
                armed = true
                state.phase = .armed
            }
            let local = provider.state
            // The provider may take a new observation while producing its
            // snapshot. Read time afterward so that observation is not
            // incorrectly rejected as being in the future.
            let reportNow = try readInstant()
            switch local.status {
            case .failed: throw SyncPlaybackFailure.provider
            case .playing: state.phase = .playing
            case .paused: state.phase = .paused
            case .ended: state.phase = .ended
            default: break
            }
            if remote.status == .playing, local.status == .playing, let observed = local.observedElapsedNanos,
                let reportEstimate = usableClock(at: reportNow),
                observed >= 0, observed <= reportNow, reportNow - observed <= 500_000_000,
                lastObservation == nil || observed > lastObservation!,
                lastReport == nil || reportNow - lastReport! >= 1_000_000_000
            {
                guard (0...track.durationMillis).contains(local.positionMillis) else {
                    throw SyncPlaybackFailure.provider
                }
                var event = Appljamkit_V1_ClientEvent()
                event.clockID = identity.clock
                event.roomSessionID = identity.session
                event.drift.reportedPositionMillis = local.positionMillis
                event.drift.observedServerElapsedNanos = try reportEstimate.serverTime(local: observed)
                event.drift.playbackStateVersion = remote.stateVersion
                event.drift.clockUncertaintyNanos = try reportEstimate.uncertainty(
                    forObservation: observed, at: reportNow)
                event.drift.canSeek = provider.capabilities.seeking
                guard try await connection.sendSignal(event) else { throw SyncPlaybackFailure.signalQueue }
                try check(id)
                lastReport = reportNow
                lastObservation = observed
            }
            // Sending a report may suspend. Re-read the room, clock and time
            // before applying a correction to a newer local state.
            try check(id)
            let correctionNow = try readInstant()
            if let feedback = latest.driftFeedback, let fresh = usableClock(at: correctionNow),
                feedback.clockID == identity.clock, feedback.roomSessionID == identity.session
            {
                let assessment = feedback.assessment
                let key = FeedbackKey(version: assessment.playbackStateVersion, count: assessment.correctionCount)
                if key != lastFeedback {
                    lastFeedback = key
                    let current = try playback(identity)
                    let serverNow = try fresh.serverTime(local: correctionNow)
                    if assessment.action == .suggestSeek, current.status == .playing, provider.state.status == .playing,
                        provider.capabilities.seeking, assessment.playbackStateVersion == current.stateVersion,
                        feedback.receivedNanos >= 0, correctionNow >= feedback.receivedNanos,
                        correctionNow - feedback.receivedNanos <= 1_000_000_000,
                        assessment.observedServerElapsedNanos > 0, serverNow >= assessment.observedServerElapsedNanos,
                        serverNow - assessment.observedServerElapsedNanos <= 1_000_000_000,
                        lastSeek == nil || correctionNow - lastSeek! >= 5_000_000_000
                    {
                        try provider.seek(
                            positionMillis: PlaybackTimeline.position(
                                current, serverNow: serverNow, durationMillis: track.durationMillis))
                        lastSeek = correctionNow
                        if state.corrections < .max { state.corrections += 1 }
                    }
                }
            }
            try await Task.sleep(for: .milliseconds(100))
        }
    }
    private struct FeedbackKey: Equatable { let version, count: UInt64 }
    private func finish() async {
        stopped = true
        provider.pause()
        let work = operation
        work?.cancel()
        await work?.value
        operation = nil
        finished = true
        state.phase = .closed
        for observer in observers.values { observer.finish() }
        observers.removeAll()
    }
}
