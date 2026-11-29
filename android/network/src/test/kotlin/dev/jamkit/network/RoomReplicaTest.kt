package dev.jamkit.network

import appljamkit.v1.Events.*
import appljamkit.v1.Playback.*
import appljamkit.v1.Queue.*
import org.junit.Assert.*
import org.junit.Test

internal fun playback(generation: Long = 2): PlaybackState = PlaybackState.newBuilder().setClockId("clock").setRoomSessionId("session")
    .setStatus(PlaybackStatus.PLAYBACK_STATUS_IDLE).setGeneration(generation).build()
internal fun snapshot(sequence: Long = 4, version: Long = 3): ServerEvent {
    val room = RoomState.newBuilder().setRoomId("room").setHostId("host").addParticipantIds("host")
        .setClockId("clock").setRoomSessionId("session").setLastSequence(sequence).setStateVersion(version).setPlayback(playback()).build()
    return envelope(sequence, version).setSnapshot(room).build()
}
internal fun envelope(sequence: Long = 0, version: Long = 3): ServerEvent.Builder = ServerEvent.newBuilder()
    .setClockId("clock").setRoomSessionId("session").setServerElapsedNanos(100).setSequence(sequence).setStateVersion(version)
internal fun boundary(sequence: Long = 4, version: Long = 3): ServerEvent = envelope().setRecoveryComplete(
    RecoveryComplete.newBuilder().setThroughSequence(sequence).setStateVersion(version).setPlaybackGeneration(2)).build()
internal fun recoveredReplica(sequence: Long = 4, version: Long = 3) = RoomReplica("room").apply { apply(snapshot(sequence, version)); apply(boundary(sequence, version)) }

class RoomReplicaTest {
    @Test fun requiresSnapshotAndMatchingRecoveryBoundaryBeforeStamping() {
        val r = RoomReplica("room")
        assertThrows(RoomProtocolException::class.java) { r.apply(boundary()) }
        r.apply(snapshot())
        assertTrue(r.recovering)
        assertThrows(RoomProtocolException::class.java) { r.stamp(ClientEvent.getDefaultInstance()) }
        assertThrows(RoomProtocolException::class.java) { r.apply(boundary(5)) }
        r.apply(boundary())
        assertFalse(r.recovering)
        val stamped = r.stamp(ClientEvent.getDefaultInstance())
        assertEquals("clock", stamped.clockId); assertEquals("session", stamped.roomSessionId); assertEquals(3L, stamped.expectedStateVersion)
        assertThrows(RoomProtocolException::class.java) { r.apply(boundary()) }
        assertThrows(RoomProtocolException::class.java) { r.apply(snapshot()) }
    }
    @Test fun rejectsMismatchedSnapshotEnvelopeAndPlaybackEpoch() {
        val original = snapshot()
        listOf(original.toBuilder().setClockId("other").build(), original.toBuilder().setSequence(5).build(),
            original.toBuilder().setSnapshot(original.snapshot.toBuilder().setRoomId("other")).build(),
            original.toBuilder().setSnapshot(original.snapshot.toBuilder().setPlayback(playback().toBuilder().setRoomSessionId("other"))).build()
        ).forEach { assertThrows(RoomProtocolException::class.java) { RoomReplica("room").apply(it) } }
    }
    @Test fun sharedEventsRequireContiguityEpochAndNondecreasingUnsignedVersion() {
        val r = recoveredReplica()
        val shared = envelope(5, 4).setPermissionChange(PermissionChange.newBuilder().setCollaborativePlayback(true)).build()
        assertTrue(r.apply(shared)); assertFalse(r.apply(shared)); assertTrue(r.room!!.collaborativePlayback)
        assertThrows(RoomProtocolException::class.java) { r.apply(shared.toBuilder().setSequence(7).build()) }
        assertThrows(RoomProtocolException::class.java) { r.apply(shared.toBuilder().setSequence(6).setStateVersion(3).build()) }
        assertThrows(RoomProtocolException::class.java) { r.apply(shared.toBuilder().setSequence(6).setClockId("new").build()) }
        val unsigned = recoveredReplica(Long.MAX_VALUE, Long.MAX_VALUE)
        unsigned.apply(shared.toBuilder().setSequence(Long.MIN_VALUE).setStateVersion(Long.MIN_VALUE).build())
        assertEquals(Long.MIN_VALUE, unsigned.room!!.lastSequence)
    }
    @Test fun privateRepliesNeverAdvanceSharedStateAndCannotClaimSharedCursors() {
        val r = recoveredReplica()
        val ack = envelope(version = 99).setCommandAccepted(CommandAccepted.newBuilder().setRequestId("request").setThroughSequence(8).setStateVersion(99)).build()
        r.apply(ack)
        assertEquals(4L, r.room!!.lastSequence); assertEquals(3L, r.room!!.stateVersion)
        assertThrows(RoomProtocolException::class.java) { r.apply(ack.toBuilder().setSequence(5).build()) }
        assertThrows(RoomProtocolException::class.java) { r.apply(ack.toBuilder().setStateVersion(98).build()) }
    }
    @Test fun sharedEventBeforeBoundaryAndUnknownPayloadAreRejected() {
        val r = RoomReplica("room"); r.apply(snapshot())
        assertThrows(RoomProtocolException::class.java) { r.apply(envelope(5).setQueue(QueueState.getDefaultInstance()).build()) }
        assertThrows(RoomProtocolException::class.java) { recoveredReplica().apply(envelope().build()) }
    }
    @Test fun updatesFullReplicaAcrossPresenceQueuePreparationScheduleAndEnd() {
        val r = recoveredReplica()
        r.apply(envelope(5, 4).setPresence(Presence.newBuilder().setParticipantId("guest").setJoined(true)).build())
        assertEquals(listOf("host", "guest"), r.room!!.participantIdsList)
        r.apply(envelope(6, 5).setHostTransfer(HostTransfer.newBuilder().setNewHostId("guest")).build())
        assertEquals("guest", r.room!!.hostId)
        r.apply(envelope(7, 6).setQueue(QueueState.newBuilder().addItems(QueueItem.newBuilder().setId("q"))).build())
        assertEquals("q", r.room!!.queue.getItems(0).id)
        r.apply(envelope(8, 7).setPrepare(TrackPrepare.newBuilder().setTrackId("demo:tone").setProvider("demo").setDurationMillis(30000).setAutoAdvance(true).setGeneration(3)).build())
        assertEquals(PlaybackStatus.PLAYBACK_STATUS_PREPARING, r.room!!.playback.status)
        assertTrue(r.room!!.playback.autoAdvance)
        val state = playback(3).toBuilder().setStatus(PlaybackStatus.PLAYBACK_STATUS_SCHEDULED).setTrackId("demo:tone").setDurationMillis(30000).build()
        r.apply(envelope(9, 8).setSchedule(PlaybackSchedule.newBuilder().setState(state).setGeneration(3)).build())
        assertEquals(state, r.room!!.playback)
        r.apply(envelope(10, 9).setRoomEnded(EndRoom.getDefaultInstance()).build())
        assertTrue(r.ended)
        assertThrows(RoomProtocolException::class.java) { r.stamp(ClientEvent.getDefaultInstance()) }
    }
    @Test fun rejectsMalformedPlaybackAndDoesNotRollBackOlderGenerations() {
        val r = recoveredReplica()
        val bad = listOf(playback().toBuilder().setPositionMillis(-1).build(), playback().toBuilder().setDurationMillis(86400001).build(),
            playback().toBuilder().setStatus(PlaybackStatus.PLAYBACK_STATUS_ENDED).setDurationMillis(30).setPositionMillis(29).build(),
            playback().toBuilder().setAutoAdvance(true).build())
        bad.forEach { p -> assertThrows(RoomProtocolException::class.java) { r.apply(envelope(5, 4).setPlaybackState(p).build()) } }
        r.apply(envelope(5, 4).setPlaybackState(playback(1)).build())
        assertEquals(2L, r.room!!.playback.generation)
        assertEquals(5L, r.room!!.lastSequence)
    }
}
