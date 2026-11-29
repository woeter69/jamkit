@file:OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
package dev.jamkit.android.room

import appljamkit.v1.Events.*
import appljamkit.v1.Room.*
import appljamkit.v1.Playback.PlaybackState
import appljamkit.v1.Playback.PlaybackStatus as RemoteStatus
import appljamkit.v1.Queue.*
import dev.jamkit.android.audio.*
import dev.jamkit.network.*
import io.grpc.Status
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test

class JamCoordinatorTest {
    private class Provider : AudioProvider {
        override val state = MutableStateFlow(PlaybackSnapshot())
        override val capabilities = ProviderCapabilities(true, true)
        var pauses = 0
        override fun search(query: String) = DemoCatalog.search(query)
        override fun resolve(id: String) = DemoCatalog.find(id)
        override suspend fun prepare(id: String) {}
        override fun playAt(elapsedRealtimeNanos: Long, positionMillis: Long) {}
        override fun pause() { pauses++ }
        override fun seek(positionMillis: Long) {}
        override fun close() {}
    }
    private class Binding(var drainMillis: Long = 0) : JamBinding {
        override val roomState = MutableStateFlow(RoomSessionState(connection = RoomConnection.Ready,
            room = RoomState.newBuilder().setRoomId("room").setName("Evening").setHostId("host").setClockId("clock").setRoomSessionId("session")
                .addParticipantIds("host").addParticipantIds("guest").setPlayback(PlaybackState.newBuilder().setStatus(RemoteStatus.PLAYBACK_STATUS_IDLE))
                .setQueue(QueueState.newBuilder().addItems(QueueItem.newBuilder().setId("item").setProvider("demo").setTrackId(DemoCatalog.tracks[0].id).setAddedBy("host").setDurationMillis(30_000))).build()))
        override val audioState = MutableStateFlow(SyncPlaybackState())
        private val stop = CompletableDeferred<Unit>()
        var closed = false
        var drained = false
        val commands = mutableListOf<ClientEvent>()
        val foregrounds = mutableListOf<Boolean>()
        var resumed = 0
        var retried = 0
        override suspend fun run() { try { stop.await() } finally { withContext(NonCancellable) { delay(drainMillis); drained = true } } }
        override suspend fun submit(command: ClientEvent): CommandSubmission {
            commands.add(command)
            val id = "command-${commands.size}"
            roomState.value = roomState.value.copy(command = CommandOutcome(id, CommandStatus.Pending))
            return CommandSubmission(SubmissionStatus.Submitted, id)
        }
        fun accepted() { roomState.value = roomState.value.copy(command = roomState.value.command!!.copy(status = CommandStatus.Accepted)) }
        override suspend fun acknowledgeUncertain(requestId: String): Boolean { roomState.value = roomState.value.copy(command = null); return true }
        override suspend fun setForeground(active: Boolean) { foregrounds.add(active) }
        override suspend fun resume() { resumed++ }
        override suspend fun retryConnection(): Boolean {
            if (roomState.value.connection != RoomConnection.WaitingForRetry) return false
            retried++; roomState.value = roomState.value.copy(connection = RoomConnection.Reconnecting); return true
        }
        override fun close() { closed = true; stop.complete(Unit) }
    }
    private class Connection(val binding: Binding = Binding()) : JamConnection {
        var closed = false
        var identityDelay = 0L
        var createDelay = 0L
        var createError: Exception? = null
        var identityError: Exception? = null
        var who = "host"
        var joinedWho = "host"
        var creates = 0
        var joins = 0
        var joinDelay = 0L
        var joinError: Exception? = null
        override suspend fun identity(): GetIdentityResponse {
            delay(identityDelay); identityError?.let { throw it }
            return GetIdentityResponse.newBuilder().setParticipantId(who).setTokenExpiresUnixMillis(60_000).build()
        }
        override suspend fun create(name: String, collaborative: Boolean): CreateRoomResponse {
            creates++; delay(createDelay); createError?.let { throw it }
            return CreateRoomResponse.newBuilder().setRoomId("room").setInviteCode("invite").build()
        }
        override suspend fun join(code: String): JoinRoomResponse {
            joins++; delay(joinDelay); joinError?.let { throw it }; return JoinRoomResponse.newBuilder().setRoomId("room").setParticipantId(joinedWho).build()
        }
        override fun bind(roomId: String, participantId: String, provider: AudioProvider) = binding
        override fun close() { closed = true }
    }
    private fun TestScope.coordinator(connection: Connection): JamCoordinator = JamCoordinator(backgroundScope, JamConnector { _, _, _ -> connection }, Provider()) {}
    private fun TestScope.connect(coordinator: JamCoordinator) { coordinator.connect("localhost", "7443", "test-token", null); runCurrent() }
    private fun TestScope.enter(coordinator: JamCoordinator) { connect(coordinator); coordinator.create("Evening", false); runCurrent() }

    @Test fun verifiesIdentityBeforeRoomCreationAndDoesNotExposeTokenInState() = runTest {
        val connection = Connection(); val coordinator = coordinator(connection)
        connect(coordinator)
        assertEquals(JamPhase.Ready, coordinator.state.value.phase); assertEquals("host", coordinator.state.value.participantId)
        assertFalse(coordinator.state.value.toString().contains("test-token"))
        coordinator.create("Evening", false); runCurrent()
        assertEquals(JamPhase.InRoom, coordinator.state.value.phase); assertTrue(coordinator.state.value.canControl)
        assertEquals("Evening", coordinator.state.value.room!!.room!!.name)
        coordinator.close(); runCurrent(); assertTrue(connection.closed); assertTrue(connection.binding.closed)
    }
    @Test fun canceledIdentityLookupClosesItsCandidateAndCannotPublishReady() = runTest {
        val connection = Connection().apply { identityDelay = 500 }
        val coordinator = coordinator(connection); connect(coordinator)
        assertEquals(JamPhase.Connecting, coordinator.state.value.phase)
        coordinator.leave(true); runCurrent(); advanceTimeBy(600); runCurrent()
        assertEquals(JamPhase.Offline, coordinator.state.value.phase); assertTrue(connection.closed)
        coordinator.close()
    }
    @Test fun identityFailureAndOldServerAreActionableAndReleaseChannel() = runTest {
        for ((error, problem) in listOf(Status.UNAUTHENTICATED.asException() to JamProblem.Authentication, Status.UNIMPLEMENTED.asException() to JamProblem.IncompatibleServer)) {
            val connection = Connection().apply { identityError = error }; val coordinator = coordinator(connection); connect(coordinator)
            assertEquals(JamPhase.Offline, coordinator.state.value.phase); assertEquals(problem, coordinator.state.value.problem)
            assertTrue(connection.closed); coordinator.close()
        }
    }
    @Test fun noRoomOperationsBeforeIdentityAndInvalidEndpointsNeverOpen() = runTest {
        var opens = 0; val connection = Connection()
        val coordinator = JamCoordinator(backgroundScope, JamConnector { _, _, _ -> opens++; connection }, Provider()) {}
        coordinator.create("Evening", false); coordinator.join("invite")
        assertEquals(0, connection.creates); assertEquals(0, connection.joins)
        coordinator.connect("https://host/path", "7443", "token", null); runCurrent()
        assertEquals(0, opens); assertEquals(JamProblem.Endpoint, coordinator.state.value.problem)
        coordinator.close()
    }
    @Test fun enteringTakesPlayerBeforeTheRpcAndLeavingDrainsItBeforeLocalReuse() = runTest {
        val connection = Connection(Binding(250)).apply { createDelay = 100 }
        var taken = false
        val coordinator = JamCoordinator(backgroundScope, JamConnector { _, _, _ -> connection }, Provider()) { taken = true }
        connect(coordinator); coordinator.create("Evening", false); runCurrent()
        assertTrue(taken); assertTrue(coordinator.state.value.ownsPlayer)
        advanceTimeBy(100); runCurrent(); assertEquals(JamPhase.InRoom, coordinator.state.value.phase)
        coordinator.leave(); runCurrent(); assertEquals(JamPhase.Leaving, coordinator.state.value.phase)
        coordinator.leave(); runCurrent() // Repeated leave must not bypass the first drain.
        assertEquals(JamPhase.Leaving, coordinator.state.value.phase)
        advanceTimeBy(300); runCurrent()
        assertTrue(connection.binding.drained); assertEquals(JamPhase.Ready, coordinator.state.value.phase)
        assertFalse(coordinator.state.value.ownsPlayer); coordinator.close()
    }
    @Test fun roomCreationWithLostResponseIsNeverAutomaticallyRetried() = runTest {
        val connection = Connection().apply { createError = Status.UNAVAILABLE.asException() }; val coordinator = coordinator(connection)
        connect(coordinator); coordinator.create("Evening", false); runCurrent(); advanceTimeBy(1000); runCurrent()
        assertEquals(1, connection.creates); assertEquals(JamProblem.UncertainCreation, coordinator.state.value.problem)
        assertEquals(JamPhase.Ready, coordinator.state.value.phase); coordinator.close()
    }
    @Test fun joinRequiresReturnedIdentityToMatchVerifiedIdentity() = runTest {
        val connection = Connection().apply { joinedWho = "other" }; val coordinator = coordinator(connection)
        connect(coordinator); coordinator.join("invite"); runCurrent()
        assertEquals(JamPhase.Ready, coordinator.state.value.phase); assertNotNull(coordinator.state.value.problem)
        assertFalse(coordinator.state.value.ownsPlayer); coordinator.close()
    }
    @Test fun queueAndPlaybackActionsUseProtocolAndRespectPendingState() = runTest {
        val connection = Connection(); val coordinator = coordinator(connection); enter(coordinator)
        coordinator.addTrack(DemoCatalog.tracks[1].id); runCurrent()
        val add = connection.binding.commands.single().queue
        assertEquals(QueueMutation.Action.ACTION_ADD, add.action); assertEquals("demo", add.item.provider)
        assertEquals(30_000L, add.item.durationMillis); assertTrue(add.item.id.isNotEmpty())
        coordinator.playQueue("item"); runCurrent(); assertEquals(1, connection.binding.commands.size)
        connection.binding.accepted(); runCurrent(); coordinator.playQueue("item", true); runCurrent()
        assertEquals("item", connection.binding.commands.last().play.queueItemId); assertTrue(connection.binding.commands.last().play.autoAdvance)
        coordinator.close(); runCurrent()
    }
    @Test fun guestsCanQueueAndVoteButCannotControlHostPlaybackOrOtherItems() = runTest {
        val connection = Connection().apply { who = "guest"; joinedWho = "guest" }; val coordinator = coordinator(connection)
        connect(coordinator); coordinator.join("invite"); runCurrent()
        assertFalse(coordinator.state.value.host); assertFalse(coordinator.state.value.canControl)
        coordinator.playQueue("item"); coordinator.endRoom(); coordinator.removeQueue("item"); coordinator.collaborative(true); runCurrent()
        assertTrue(connection.binding.commands.isEmpty())
        coordinator.vote("item"); runCurrent(); assertEquals(QueueMutation.Action.ACTION_VOTE, connection.binding.commands.single().queue.action)
        coordinator.close(); runCurrent()
    }
    @Test fun uncertaintyRequiresExplicitReviewAndBackgroundRoutesToBinding() = runTest {
        val connection = Connection(); val coordinator = coordinator(connection); enter(coordinator)
        connection.binding.roomState.value = connection.binding.roomState.value.copy(command = CommandOutcome("unknown", CommandStatus.Uncertain)); runCurrent()
        assertFalse(coordinator.state.value.canMutate)
        coordinator.addTrack(DemoCatalog.tracks[0].id); runCurrent(); assertTrue(connection.binding.commands.isEmpty())
        coordinator.acknowledgeUncertain(); runCurrent(); assertTrue(coordinator.state.value.canMutate)
        coordinator.setForeground(false); runCurrent(); assertEquals(false, connection.binding.foregrounds.last())
        coordinator.resumeLocal(); runCurrent(); assertEquals(1, connection.binding.resumed)
        coordinator.close(); runCurrent()
    }
    @Test fun expiredAuthenticationDropsCredentialsOnLeave() = runTest {
        val connection = Connection(); val coordinator = coordinator(connection); enter(coordinator)
        connection.binding.roomState.value = connection.binding.roomState.value.copy(connection = RoomConnection.Failed, failure = RoomFailure.Authentication); runCurrent()
        coordinator.leave(); runCurrent()
        assertEquals(JamPhase.Offline, coordinator.state.value.phase); assertTrue(connection.closed)
        coordinator.close()
    }
    @Test fun invitationNeverConnectsOrJoinsUntilExplicitMatchingAuthenticatedConfirmation() = runTest {
        val connection = Connection(); val coordinator = coordinator(connection)
        coordinator.invitations.receive("jamkit://join/invite?host=invited.example&port=7443")
        coordinator.joinPendingInvitation(); runCurrent()
        assertEquals(JamPhase.Offline, coordinator.state.value.phase); assertEquals(0, connection.joins)
        connect(coordinator); coordinator.joinPendingInvitation(); runCurrent()
        assertEquals(0, connection.joins); assertNotNull(coordinator.invitations.state.value)
        coordinator.connect("invited.example", "7443", "test-token", null); runCurrent()
        coordinator.joinPendingInvitation(); runCurrent()
        assertEquals(1, connection.joins); assertEquals(JamPhase.InRoom, coordinator.state.value.phase)
        assertNull(coordinator.invitations.state.value); coordinator.close()
    }
    @Test fun failedInvitationJoinPreservesInvitationForReviewAndRetry() = runTest {
        val connection = Connection().apply { joinError = Status.NOT_FOUND.asException() }
        val coordinator = coordinator(connection); connect(coordinator)
        coordinator.invitations.receive("jamkit://join/expired?host=localhost&port=7443")
        coordinator.joinPendingInvitation(); runCurrent()
        assertEquals(JamProblem.Invite, coordinator.state.value.problem)
        assertNotNull(coordinator.invitations.state.value); assertEquals(1, connection.joins)
        coordinator.close()
    }
    @Test fun completingOlderInvitationCannotDismissNewerArrivalOrReplaceActiveRoom() = runTest {
        val connection = Connection().apply { joinDelay = 500 }
        val coordinator = coordinator(connection); connect(coordinator)
        coordinator.invitations.receive("jamkit://join/first?host=localhost&port=7443")
        coordinator.joinPendingInvitation(); runCurrent()
        coordinator.invitations.receive("jamkit://join/second?host=localhost&port=7443")
        advanceTimeBy(600); runCurrent()
        assertEquals("second", coordinator.invitations.state.value!!.link!!.code)
        coordinator.joinPendingInvitation(); runCurrent()
        assertEquals(1, connection.joins); assertFalse(connection.binding.closed)
        coordinator.close()
    }

    @Test fun reconnectOnlyRoutesToCurrentPausedBindingAndNeverCreatesOrJoinsAgain() = runTest {
        val connection = Connection(); val coordinator = coordinator(connection); enter(coordinator)
        coordinator.reconnectRoom(); runCurrent(); assertEquals(0, connection.binding.retried)
        connection.binding.roomState.value = connection.binding.roomState.value.copy(connection = RoomConnection.WaitingForRetry, failure = RoomFailure.RetryLimit); runCurrent()
        coordinator.reconnectRoom(); coordinator.reconnectRoom(); runCurrent()
        assertEquals(1, connection.binding.retried); assertEquals(1, connection.creates); assertEquals(0, connection.joins)
        assertTrue(coordinator.state.value.ownsPlayer); assertFalse(coordinator.state.value.canMutate)
        coordinator.leave(); runCurrent(); coordinator.reconnectRoom(); runCurrent()
        assertEquals(1, connection.binding.retried); coordinator.close()
    }

}
