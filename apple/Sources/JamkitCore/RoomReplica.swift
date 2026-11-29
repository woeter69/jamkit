import JamkitProtocol

public enum RoomProtocolError: Error, Equatable, Sendable {
    case invalidEpoch
    case invalidRecovery
    case sequenceGap
    case invalidPlayback
    case notReady
}

/// One connection's ordered replica. A session actor must own this value;
/// views consume snapshots rather than mutate the replica. Reconnect starts a
/// new replica and must separately reconcile confirmed-command recovery floors.
public struct RoomReplica: Sendable {
    public let roomID: String
    public private(set) var room: Appljamkit_V1_RoomState?
    public private(set) var recovering = true
    public private(set) var ended = false
    private var baselineVersion: UInt64 = 0
    private var baselineGeneration: UInt64 = 0

    public init(roomID: String) {
        self.roomID = roomID
    }

    /// Private replies do not advance the shared cursor. Duplicates return
    /// false. Validation failures leave this value unchanged.
    @discardableResult
    public mutating func apply(_ event: Appljamkit_V1_ServerEvent) throws -> Bool {
        var candidate = self
        let accepted = try candidate.applyValidated(event)
        self = candidate
        return accepted
    }

    public func stamp(_ event: Appljamkit_V1_ClientEvent) throws -> Appljamkit_V1_ClientEvent {
        guard let room, !recovering, !ended else { throw RoomProtocolError.notReady }
        var stamped = event
        stamped.clockID = room.clockID
        stamped.roomSessionID = room.roomSessionID
        stamped.expectedStateVersion = room.stateVersion
        return stamped
    }

    private mutating func applyValidated(_ event: Appljamkit_V1_ServerEvent) throws -> Bool {
        guard !event.clockID.isEmpty, !event.roomSessionID.isEmpty,
            event.serverElapsedNanos >= 0
        else { throw RoomProtocolError.invalidEpoch }
        guard let payload = event.payload else { throw RoomProtocolError.invalidRecovery }
        if case .snapshot(let snapshot) = payload {
            guard room == nil, !roomID.isEmpty, snapshot.roomID == roomID,
                snapshot.clockID == event.clockID, snapshot.roomSessionID == event.roomSessionID,
                snapshot.lastSequence == event.sequence, snapshot.stateVersion == event.stateVersion
            else { throw RoomProtocolError.invalidRecovery }
            if snapshot.hasPlayback { try validate(snapshot.playback, event: event) }
            room = snapshot
            baselineVersion = snapshot.stateVersion
            baselineGeneration = snapshot.playback.generation
            return true
        }
        guard let current = room else { throw RoomProtocolError.invalidRecovery }
        guard event.clockID == current.clockID, event.roomSessionID == current.roomSessionID
        else { throw RoomProtocolError.invalidEpoch }

        if case .recoveryComplete(let boundary) = payload {
            guard recovering, event.sequence == 0, boundary.throughSequence == current.lastSequence,
                boundary.stateVersion == baselineVersion, boundary.playbackGeneration == baselineGeneration
            else { throw RoomProtocolError.invalidRecovery }
            recovering = false
            return true
        }
        switch payload {
        case .clockReply, .error, .heartbeat, .driftAssessment, .commandAccepted:
            guard event.sequence == 0 else { throw RoomProtocolError.invalidRecovery }
            if case .commandAccepted(let accepted) = payload {
                guard !recovering, !accepted.requestID.isEmpty, accepted.stateVersion == event.stateVersion
                else { throw RoomProtocolError.invalidRecovery }
            }
            return true
        default:
            guard event.sequence != 0, !recovering else { throw RoomProtocolError.invalidRecovery }
        }
        if event.sequence <= current.lastSequence { return false }
        guard !ended else { throw RoomProtocolError.notReady }
        guard current.lastSequence != .max, event.sequence == current.lastSequence + 1
        else { throw RoomProtocolError.sequenceGap }
        guard event.stateVersion >= current.stateVersion else { throw RoomProtocolError.invalidRecovery }

        var next = current
        next.lastSequence = event.sequence
        next.stateVersion = event.stateVersion
        next.serverElapsedNanos = event.serverElapsedNanos
        switch payload {
        case .presence(let presence):
            guard !presence.participantID.isEmpty else { throw RoomProtocolError.invalidRecovery }
            if presence.joined {
                if !next.participantIds.contains(presence.participantID) {
                    next.participantIds.append(presence.participantID)
                }
            } else {
                next.participantIds.removeAll { $0 == presence.participantID }
            }
        case .queue(let queue): next.queue = queue
        case .hostTransfer(let transfer): next.hostID = transfer.newHostID
        case .permissionChange(let change): next.collaborativePlayback = change.collaborativePlayback
        case .prepare(let prepare):
            var playback = Appljamkit_V1_PlaybackState()
            playback.trackID = prepare.trackID
            playback.generation = prepare.generation
            playback.positionMillis = prepare.positionMillis
            playback.queueItemID = prepare.queueItemID
            playback.provider = prepare.provider
            playback.durationMillis = prepare.durationMillis
            playback.autoAdvance = prepare.autoAdvance
            playback.status = .preparing
            playback.stateVersion = event.stateVersion
            playback.clockID = event.clockID
            playback.roomSessionID = event.roomSessionID
            playback.referenceServerElapsedNanos = event.serverElapsedNanos
            try validate(playback, event: event)
            if prepare.generation >= current.playback.generation { next.playback = playback }
        case .schedule(let schedule):
            guard schedule.hasState, schedule.generation == schedule.state.generation
            else { throw RoomProtocolError.invalidPlayback }
            try validate(schedule.state, event: event)
            if schedule.generation >= current.playback.generation { next.playback = schedule.state }
        case .playbackState(let playback):
            try validate(playback, event: event)
            if playback.generation >= current.playback.generation { next.playback = playback }
        case .roomEnded: ended = true
        default: throw RoomProtocolError.invalidRecovery
        }
        room = next
        return true
    }

    private func validate(_ playback: Appljamkit_V1_PlaybackState, event: Appljamkit_V1_ServerEvent) throws {
        guard playback.clockID == event.clockID, playback.roomSessionID == event.roomSessionID
        else { throw RoomProtocolError.invalidEpoch }
        let maximum: Int64 = 86_400_000
        guard playback.referenceServerElapsedNanos >= 0, playback.scheduledStartElapsedNanos >= 0,
            (0...maximum).contains(playback.positionMillis), (0...maximum).contains(playback.durationMillis),
            playback.durationMillis == 0 || playback.positionMillis <= playback.durationMillis,
            !playback.autoAdvance || (playback.provider == "demo" && playback.durationMillis > 0)
        else { throw RoomProtocolError.invalidPlayback }
        switch playback.status {
        case .idle, .preparing, .scheduled, .playing, .paused, .buffering: break
        case .ended:
            guard playback.durationMillis > 0, playback.positionMillis == playback.durationMillis
            else { throw RoomProtocolError.invalidPlayback }
        default: throw RoomProtocolError.invalidPlayback
        }
    }
}
