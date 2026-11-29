package dev.jamkit.network

import appljamkit.v1.Events.*
import appljamkit.v1.Playback.*

internal class RoomProtocolException(val reason: String) : Exception(reason)
internal fun unsignedCompare(a: Long, b: Long) = java.lang.Long.compareUnsigned(a, b)

/** One connection's ordered replica. Owned by RoomSession's mutex; never read directly by views. */
internal class RoomReplica(private val roomId: String) {
    var room: RoomState? = null
        private set
    var recovering = true
        private set
    var ended = false
        private set
    private var baselineVersion = 0L
    private var baselineGeneration = 0L

    fun apply(event: ServerEvent): Boolean {
        need(event.clockId.isNotEmpty() && event.roomSessionId.isNotEmpty() && event.serverElapsedNanos >= 0, "Invalid stream epoch")
        if (event.hasSnapshot()) {
            val snapshot = event.snapshot
            need(room == null && snapshot.roomId == roomId, "Unexpected snapshot")
            need(snapshot.clockId == event.clockId && snapshot.roomSessionId == event.roomSessionId &&
                snapshot.lastSequence == event.sequence && snapshot.stateVersion == event.stateVersion, "Snapshot envelope mismatch")
            if (snapshot.hasPlayback()) validatePlayback(snapshot.playback, event)
            room = snapshot
            baselineVersion = snapshot.stateVersion
            baselineGeneration = snapshot.playback.generation
            return true
        }
        val current = room ?: throw RoomProtocolException("Snapshot required")
        need(event.clockId == current.clockId && event.roomSessionId == current.roomSessionId, "Stream epoch changed")
        if (event.hasRecoveryComplete()) {
            val complete = event.recoveryComplete
            need(recovering && event.sequence == 0L && complete.throughSequence == current.lastSequence &&
                complete.stateVersion == baselineVersion && complete.playbackGeneration == baselineGeneration, "Recovery boundary mismatch")
            recovering = false
            return true
        }
        when (event.payloadCase) {
            ServerEvent.PayloadCase.CLOCK_REPLY, ServerEvent.PayloadCase.ERROR, ServerEvent.PayloadCase.HEARTBEAT,
            ServerEvent.PayloadCase.DRIFT_ASSESSMENT, ServerEvent.PayloadCase.COMMAND_ACCEPTED -> {
                need(event.sequence == 0L, "Private event has a shared cursor")
                if (event.hasCommandAccepted()) need(!recovering && event.commandAccepted.requestId.isNotEmpty() &&
                    event.commandAccepted.stateVersion == event.stateVersion, "Invalid command confirmation")
                return true
            }
            ServerEvent.PayloadCase.PRESENCE, ServerEvent.PayloadCase.PREPARE, ServerEvent.PayloadCase.SCHEDULE,
            ServerEvent.PayloadCase.QUEUE, ServerEvent.PayloadCase.HOST_TRANSFER, ServerEvent.PayloadCase.PLAYBACK_STATE,
            ServerEvent.PayloadCase.PERMISSION_CHANGE, ServerEvent.PayloadCase.ROOM_ENDED -> need(event.sequence != 0L && !recovering, "Shared event before recovery")
            else -> throw RoomProtocolException("Unknown stream event")
        }
        if (unsignedCompare(event.sequence, current.lastSequence) <= 0) return false
        need(current.lastSequence != -1L && event.sequence == current.lastSequence + 1, "Shared event sequence gap")
        need(unsignedCompare(event.stateVersion, current.stateVersion) >= 0, "Room version regressed")
        val next = current.toBuilder().setLastSequence(event.sequence).setStateVersion(event.stateVersion).setServerElapsedNanos(event.serverElapsedNanos)
        when (event.payloadCase) {
            ServerEvent.PayloadCase.PRESENCE -> {
                val p = event.presence
                need(p.participantId.isNotEmpty(), "Empty participant")
                val participants = current.participantIdsList.toMutableSet()
                if (p.joined) participants.add(p.participantId) else participants.remove(p.participantId)
                next.clearParticipantIds().addAllParticipantIds(participants)
            }
            ServerEvent.PayloadCase.QUEUE -> next.setQueue(event.queue)
            ServerEvent.PayloadCase.HOST_TRANSFER -> next.setHostId(event.hostTransfer.newHostId)
            ServerEvent.PayloadCase.PERMISSION_CHANGE -> next.setCollaborativePlayback(event.permissionChange.collaborativePlayback)
            ServerEvent.PayloadCase.PREPARE -> {
                val p = event.prepare
                val playback = PlaybackState.newBuilder().setTrackId(p.trackId).setGeneration(p.generation)
                    .setPositionMillis(p.positionMillis).setQueueItemId(p.queueItemId).setProvider(p.provider)
                    .setDurationMillis(p.durationMillis).setAutoAdvance(p.autoAdvance).setStatus(PlaybackStatus.PLAYBACK_STATUS_PREPARING)
                    .setStateVersion(event.stateVersion).setClockId(event.clockId).setRoomSessionId(event.roomSessionId)
                    .setReferenceServerElapsedNanos(event.serverElapsedNanos).build()
                validatePlayback(playback, event)
                if (unsignedCompare(p.generation, current.playback.generation) >= 0) next.setPlayback(playback)
            }
            ServerEvent.PayloadCase.SCHEDULE -> {
                need(event.schedule.hasState() && event.schedule.generation == event.schedule.state.generation, "Invalid schedule generation")
                validatePlayback(event.schedule.state, event)
                if (unsignedCompare(event.schedule.generation, current.playback.generation) >= 0) next.setPlayback(event.schedule.state)
            }
            ServerEvent.PayloadCase.PLAYBACK_STATE -> {
                validatePlayback(event.playbackState, event)
                if (unsignedCompare(event.playbackState.generation, current.playback.generation) >= 0) next.setPlayback(event.playbackState)
            }
            ServerEvent.PayloadCase.ROOM_ENDED -> ended = true
            else -> Unit
        }
        room = next.build()
        return true
    }
    fun stamp(event: ClientEvent): ClientEvent {
        val current = room ?: throw RoomProtocolException("Snapshot required")
        need(!recovering && !ended, "Room is not ready")
        return event.toBuilder().setClockId(current.clockId).setRoomSessionId(current.roomSessionId)
            .setExpectedStateVersion(current.stateVersion).build()
    }
    private fun validatePlayback(p: PlaybackState, event: ServerEvent) {
        need(p.clockId == event.clockId && p.roomSessionId == event.roomSessionId, "Playback epoch mismatch")
        val maximum = 86_400_000L
        need(p.referenceServerElapsedNanos >= 0 && p.scheduledStartElapsedNanos >= 0 && p.positionMillis in 0..maximum &&
            p.durationMillis in 0..maximum && (p.durationMillis == 0L || p.positionMillis <= p.durationMillis), "Invalid playback bounds")
        need(!p.autoAdvance || (p.provider == "demo" && p.durationMillis > 0), "Invalid automatic advancement")
        need(p.status != PlaybackStatus.UNRECOGNIZED && p.status != PlaybackStatus.PLAYBACK_STATUS_UNSPECIFIED, "Unknown playback status")
        need(p.status != PlaybackStatus.PLAYBACK_STATUS_ENDED || (p.durationMillis > 0 && p.positionMillis == p.durationMillis), "Invalid ended position")
    }
    private fun need(valid: Boolean, reason: String) { if (!valid) throw RoomProtocolException(reason) }
}
