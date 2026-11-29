@file:OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
package dev.jamkit.network

import appljamkit.v1.Events.*
import appljamkit.v1.Queue.*
import io.grpc.Status
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test

class RoomSessionTest {
    private class Link(val drain: Boolean) {
        val sent = Channel<ClientEvent>(32)
        val events = Channel<ServerEvent>(32)
        var closed = false
    }
    private class FakeStream(private val drain: Boolean = true) : RoomStream {
        val links = Channel<Link>(32)
        var count = 0
        override fun connect(events: Flow<ClientEvent>): Flow<ServerEvent> = flow {
            coroutineScope {
                val link = Link(drain); count++; links.send(link)
                val sender = if (drain) launch { events.collect { link.sent.send(it) } } else null
                try { for (event in link.events) emit(event) }
                finally { sender?.cancel(); link.closed = true }
            }
        }
    }
    private fun TestScope.session(fake: FakeStream, config: RoomSessionConfig = RoomSessionConfig()): Pair<RoomSession, Job> {
        val session = RoomSession(fake, "room", "host", config.copy(clockSampling = false), { testScheduler.currentTime * 1_000_000 }, { 0 })
        val job = backgroundScope.launch { session.run() }
        runCurrent()
        return session to job
    }
    private suspend fun TestScope.recover(link: Link) { link.events.send(snapshot()); link.events.send(boundary()); runCurrent() }
    private val pause = ClientEvent.newBuilder().setPause(appljamkit.v1.Playback.PauseRequest.getDefaultInstance()).build()

    @Test fun handshakeFencesCommandsAndStampsCurrentState() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val link = fake.links.receive()
        val hello = link.sent.receive().hello
        assertTrue(hello.commandResults); assertTrue(hello.useElapsedTime)
        assertEquals(SubmissionStatus.NotReady, session.submit(pause).status)
        link.events.send(snapshot()); runCurrent()
        assertEquals(RoomConnection.Recovering, session.state.value.connection)
        assertEquals(SubmissionStatus.NotReady, session.submit(pause).status)
        link.events.send(boundary()); runCurrent()
        val submitted = session.submit(pause); runCurrent()
        val sent = link.sent.receive()
        assertEquals(submitted.requestId, sent.requestId); assertEquals("clock", sent.clockId)
        assertEquals("session", sent.roomSessionId); assertEquals(3L, sent.expectedStateVersion)
        assertEquals(SubmissionStatus.Busy, session.submit(pause).status)
        session.close(); runCurrent(); job.join()
        assertTrue(link.closed); assertEquals(RoomConnection.Closed, session.state.value.connection)
        assertEquals(CommandStatus.Uncertain, session.state.value.command!!.status)
    }
    @Test fun successWaitsForAcknowledgementAndSharedCatchupInEitherOrder() = runTest {
        for (ackFirst in listOf(true, false)) {
            val fake = FakeStream(); val (session, job) = session(fake); val link = fake.links.receive(); recover(link)
            val command = session.submit(pause); runCurrent()
            val ack = envelope(version = 4).setCommandAccepted(CommandAccepted.newBuilder().setRequestId(command.requestId).setThroughSequence(5).setStateVersion(4)).build()
            val shared = envelope(5, 4).setQueue(QueueState.getDefaultInstance()).build()
            link.events.send(if (ackFirst) ack else shared); runCurrent()
            assertEquals(CommandStatus.Pending, session.state.value.command!!.status)
            link.events.send(if (ackFirst) shared else ack); runCurrent()
            assertEquals(CommandStatus.Accepted, session.state.value.command!!.status)
            assertEquals(SubmissionStatus.Submitted, session.submit(pause).status)
            session.close(); runCurrent(); job.join()
        }
    }
    @Test fun matchingRejectionClearsPendingButUnrelatedRepliesDoNot() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val link = fake.links.receive(); recover(link)
        val command = session.submit(pause); runCurrent()
        link.events.send(envelope().setError(RoomError.newBuilder().setRequestId("other").setCode("STALE_STATE")).build()); runCurrent()
        assertEquals(CommandStatus.Pending, session.state.value.command!!.status)
        link.events.send(envelope().setError(RoomError.newBuilder().setRequestId(command.requestId).setCode("STALE_STATE")).build()); runCurrent()
        assertEquals(CommandStatus.Rejected, session.state.value.command!!.status)
        assertEquals("STALE_STATE", session.state.value.command!!.errorCode)
        session.close(); runCurrent(); job.join()
    }
    @Test fun matchingConfirmationCannotRegressWhileWaitingForCatchup() = runTest {
        for (sequenceRegression in listOf(true, false)) {
            val fake = FakeStream(); val (session, job) = session(fake, RoomSessionConfig(maxReconnects = 0))
            val link = fake.links.receive(); recover(link)
            val command = session.submit(pause); runCurrent()
            val ack = envelope(version = 5).setCommandAccepted(CommandAccepted.newBuilder()
                .setRequestId(command.requestId).setThroughSequence(6).setStateVersion(5)).build()
            link.events.send(ack); runCurrent()
            val sequence = if (sequenceRegression) 5L else 6L
            val version = if (sequenceRegression) 5L else 4L
            link.events.send(envelope(version = version).setCommandAccepted(ack.commandAccepted.toBuilder()
                .setThroughSequence(sequence).setStateVersion(version)).build()); runCurrent()
            assertEquals(RoomConnection.Failed, session.state.value.connection)
            assertEquals(CommandStatus.Accepted, session.state.value.command!!.status)
            session.close(); runCurrent(); job.join()
        }
    }
    @Test fun matchingRejectionCannotReplaceKnownAcceptanceDuringCatchup() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake, RoomSessionConfig(maxReconnects = 0))
        val link = fake.links.receive(); recover(link)
        val command = session.submit(pause); runCurrent()
        link.events.send(envelope(version = 5).setCommandAccepted(CommandAccepted.newBuilder()
            .setRequestId(command.requestId).setThroughSequence(6).setStateVersion(5)).build()); runCurrent()
        link.events.send(envelope().setError(RoomError.newBuilder().setRequestId(command.requestId).setCode("STALE_STATE")).build()); runCurrent()
        assertEquals(RoomConnection.Failed, session.state.value.connection)
        assertEquals(CommandStatus.Accepted, session.state.value.command!!.status)
        session.close(); runCurrent(); job.join()
    }
    @Test fun reconnectNeverReplaysPendingCommandsAndRequiresAnExplicitUncertaintyDecision() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val first = fake.links.receive(); recover(first)
        val command = session.submit(pause); runCurrent()
        first.events.close(Status.UNAVAILABLE.asException()); runCurrent()
        val second = fake.links.receive(); val hello = second.sent.receive().hello
        assertEquals(4L, hello.lastSeenSequence); assertEquals("clock", hello.knownClockId)
        assertEquals(CommandStatus.Uncertain, session.state.value.command!!.status)
        assertEquals(SubmissionStatus.NotReady, session.submit(pause).status)
        recover(second)
        assertTrue(second.sent.tryReceive().isFailure)
        assertEquals(SubmissionStatus.Uncertain, session.submit(pause).status)
        assertFalse(session.acknowledgeUncertain("wrong")); assertTrue(session.acknowledgeUncertain(command.requestId!!))
        val next = session.submit(pause); assertEquals(SubmissionStatus.Submitted, next.status); assertNotEquals(command.requestId, next.requestId)
        session.close(); runCurrent(); job.join()
    }
    @Test fun receivedAcceptanceSurvivesDisconnectBeforeLocalCatchup() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val first = fake.links.receive(); recover(first)
        val command = session.submit(pause); runCurrent()
        first.events.send(envelope(version = 4).setCommandAccepted(CommandAccepted.newBuilder()
            .setRequestId(command.requestId).setThroughSequence(5).setStateVersion(4)).build()); runCurrent()
        assertEquals(CommandStatus.Pending, session.state.value.command!!.status)
        first.events.close(Status.UNAVAILABLE.asException()); runCurrent()
        assertEquals(CommandStatus.Accepted, session.state.value.command!!.status)
        val second = fake.links.receive()
        second.events.send(snapshot(5, 4)); second.events.send(boundary(5, 4)); runCurrent()
        assertEquals(SubmissionStatus.Submitted, session.submit(pause).status)
        session.close(); runCurrent(); job.join()
    }
    @Test fun recoveryCannotRegressWithinTheSameEpochOrPredateAnAcceptance() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val first = fake.links.receive(); recover(first)
        val command = session.submit(pause); runCurrent()
        first.events.send(envelope(version = 4).setCommandAccepted(CommandAccepted.newBuilder()
            .setRequestId(command.requestId).setThroughSequence(5).setStateVersion(4)).build()); runCurrent()
        first.events.close(Status.UNAVAILABLE.asException()); runCurrent()
        val second = fake.links.receive(); second.events.send(snapshot()); runCurrent()
        assertTrue(second.closed)
        assertEquals(SubmissionStatus.NotReady, session.submit(pause).status)
        val third = fake.links.receive()
        third.events.send(snapshot(5, 4)); third.events.send(boundary(5, 4)); runCurrent()
        assertEquals(RoomConnection.Ready, session.state.value.connection)
        session.close(); runCurrent(); job.join()
    }
    @Test fun aNewEpochRequiresFreshRecoveryButCanRestartItsCursor() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val first = fake.links.receive(); recover(first)
        first.events.close(Status.UNAVAILABLE.asException()); runCurrent()
        val second = fake.links.receive()
        val original = snapshot(1, 1)
        val changed = original.toBuilder().setClockId("new-clock").setRoomSessionId("new-session")
            .setSnapshot(original.snapshot.toBuilder().setClockId("new-clock").setRoomSessionId("new-session")
                .setPlayback(playback().toBuilder().setClockId("new-clock").setRoomSessionId("new-session"))).build()
        second.events.send(changed); runCurrent()
        assertEquals(RoomConnection.Recovering, session.state.value.connection)
        second.events.send(boundary(1, 1).toBuilder().setClockId("new-clock").setRoomSessionId("new-session").build()); runCurrent()
        assertEquals(RoomConnection.Ready, session.state.value.connection)
        assertEquals("new-clock", session.state.value.room!!.clockId)
        session.close(); runCurrent(); job.join()
    }
    @Test fun sequenceGapForcesFreshRecoveryBeforeAnyMoreCommands() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val first = fake.links.receive(); recover(first)
        first.events.send(envelope(6, 5).setQueue(QueueState.getDefaultInstance()).build()); runCurrent()
        assertTrue(first.closed); assertEquals(RoomConnection.Recovering, session.state.value.connection)
        val second = fake.links.receive(); recover(second)
        assertEquals(RoomConnection.Ready, session.state.value.connection)
        assertEquals(1, session.state.value.reconnects)
        session.close(); runCurrent(); job.join()
    }
    @Test fun authenticationFailureDoesNotRetry() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val link = fake.links.receive()
        link.events.close(Status.UNAUTHENTICATED.asException()); runCurrent(); job.join()
        assertEquals(RoomConnection.Failed, session.state.value.connection); assertEquals(RoomFailure.Authentication, session.state.value.failure)
        assertEquals(1, fake.count)
    }
    @Test fun flappingDoesNotResetTheRetryBudget() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake, RoomSessionConfig(maxReconnects = 2))
        repeat(3) { val link = fake.links.receive(); recover(link); link.events.close(Status.UNAVAILABLE.asException()); runCurrent() }
        assertTrue(job.isActive); assertEquals(RoomConnection.WaitingForRetry, session.state.value.connection)
        assertEquals(3, fake.count); assertEquals(2, session.state.value.reconnects)
        assertEquals(RoomFailure.RetryLimit, session.state.value.failure)
        session.close(); runCurrent(); job.join()
    }
    @Test fun recoverySilenceAndCommandDeadlinesAreBounded() = runTest {
        for (mode in 0..2) {
            val fake = FakeStream()
            val config = RoomSessionConfig(maxReconnects = 0, recoveryTimeoutMillis = 100,
                silenceTimeoutMillis = if (mode == 2) 1000 else 100, commandTimeoutMillis = 100, heartbeatMillis = 25)
            val (session, job) = session(fake, config); val link = fake.links.receive()
            if (mode > 0) recover(link)
            if (mode == 2) { session.submit(pause); runCurrent() }
            advanceTimeBy(125); runCurrent()
            assertTrue(link.closed); assertEquals(RoomConnection.WaitingForRetry, session.state.value.connection)
            assertEquals(RoomFailure.RetryLimit, session.state.value.failure)
            if (mode == 2) assertEquals(CommandStatus.Uncertain, session.state.value.command!!.status)
            session.close(); runCurrent(); job.join()
        }
    }
    @Test fun explicitRetryKeepsUncertainOutcomeAndNeverReplaysMutation() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake, RoomSessionConfig(maxReconnects = 0))
        assertFalse(session.retryConnection())
        val first = fake.links.receive(); first.sent.receive(); recover(first)
        val command = session.submit(pause); runCurrent(); assertEquals(command.requestId, first.sent.receive().requestId)
        first.events.close(Status.UNAVAILABLE.asException()); runCurrent()
        assertTrue(first.closed); assertEquals(RoomConnection.WaitingForRetry, session.state.value.connection)
        advanceTimeBy(30_000); runCurrent(); assertEquals(1, fake.count)
        session.resampleClock(); runCurrent(); assertEquals(1, fake.count)
        assertEquals(SubmissionStatus.NotReady, session.submit(pause).status)
        assertTrue(session.retryConnection()); assertFalse(session.retryConnection()); runCurrent()
        val second = fake.links.receive(); val hello = second.sent.receive().hello
        assertEquals("session", hello.knownRoomSessionId); assertEquals("clock", hello.knownClockId)
        assertEquals(4L, hello.lastSeenSequence)
        recover(second)
        assertEquals(RoomConnection.Ready, session.state.value.connection)
        assertEquals(CommandStatus.Uncertain, session.state.value.command!!.status)
        assertEquals(1L, session.state.value.retryRounds); assertEquals(1, session.state.value.reconnects)
        assertTrue(second.sent.tryReceive().isFailure)
        assertEquals(SubmissionStatus.Uncertain, session.submit(pause).status)
        assertTrue(session.acknowledgeUncertain(command.requestId!!))
        assertEquals(SubmissionStatus.Submitted, session.submit(pause).status)
        session.close(); runCurrent(); job.join()
    }
    @Test fun eachManualRoundIsBoundedAndCloseDiscardsQueuedWake() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake, RoomSessionConfig(maxReconnects = 1))
        repeat(2) { fake.links.receive().events.close(Status.UNAVAILABLE.asException()); runCurrent() }
        assertEquals(2, fake.count); assertEquals(RoomConnection.WaitingForRetry, session.state.value.connection)
        assertTrue(session.retryConnection()); runCurrent()
        repeat(2) { fake.links.receive().events.close(Status.UNAVAILABLE.asException()); runCurrent() }
        assertEquals(4, fake.count); assertEquals(3, session.state.value.reconnects)
        assertEquals(RoomConnection.WaitingForRetry, session.state.value.connection)
        assertTrue(session.retryConnection()); session.close(); runCurrent(); job.join()
        assertEquals(4, fake.count); assertFalse(session.retryConnection())
        assertEquals(RoomConnection.Closed, session.state.value.connection)
    }
    @Test fun acceptedRecoveryFloorSurvivesExhaustionAndExplicitRetry() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake, RoomSessionConfig(maxReconnects = 0))
        val first = fake.links.receive(); recover(first)
        val command = session.submit(pause); runCurrent()
        first.events.send(envelope(version = 4).setCommandAccepted(CommandAccepted.newBuilder().setRequestId(command.requestId).setThroughSequence(5).setStateVersion(4)).build()); runCurrent()
        first.events.close(Status.UNAVAILABLE.asException()); runCurrent()
        assertEquals(CommandStatus.Accepted, session.state.value.command!!.status)
        assertTrue(session.retryConnection()); runCurrent()
        val second = fake.links.receive(); second.events.send(snapshot()); runCurrent(); job.join()
        assertTrue(second.closed); assertEquals(RoomConnection.Failed, session.state.value.connection)
        assertEquals(RoomFailure.RetryLimit, session.state.value.failure)
        assertFalse(session.retryConnection())
        assertEquals(CommandStatus.Accepted, session.state.value.command!!.status)
    }
    @Test fun authenticationPermissionAndMissingRoomRemainTerminalAfterManualRound() = runTest {
        for (status in listOf(Status.UNAUTHENTICATED, Status.PERMISSION_DENIED, Status.NOT_FOUND)) {
            val fake = FakeStream(); val (session, job) = session(fake, RoomSessionConfig(maxReconnects = 0))
            fake.links.receive().events.close(Status.UNAVAILABLE.asException()); runCurrent()
            assertTrue(session.retryConnection()); runCurrent()
            fake.links.receive().events.close(status.asException()); runCurrent(); job.join()
            assertEquals(RoomConnection.Failed, session.state.value.connection)
            assertFalse(session.retryConnection()); assertEquals(2, fake.count)
        }
    }
    @Test fun outputQueueIsBoundedAndDoesNotClaimUnsentCommands() = runTest {
        val fake = FakeStream(drain = false)
        val (session, job) = session(fake, RoomSessionConfig(maxReconnects = 0, outgoingCapacity = 1, heartbeatMillis = 25))
        val link = fake.links.receive(); recover(link)
        assertEquals(SubmissionStatus.OutgoingFull, session.submit(pause).status)
        assertNull(session.state.value.command)
        advanceTimeBy(50); runCurrent(); assertTrue(link.closed)
        assertEquals(RoomConnection.WaitingForRetry, session.state.value.connection)
        session.close(); runCurrent(); job.join()
    }
    @Test fun cancellationAndRoomEndReleaseTheStreamWithoutReconnect() = runTest {
        for (ended in listOf(true, false)) {
            val fake = FakeStream(); val (session, job) = session(fake); val link = fake.links.receive(); recover(link)
            if (ended) { link.events.send(envelope(5, 4).setRoomEnded(EndRoom.getDefaultInstance()).build()); runCurrent() }
            else { job.cancel(); runCurrent() }
            job.join(); assertTrue(link.closed); assertEquals(1, fake.count)
            assertEquals(if (ended) RoomConnection.Ended else RoomConnection.Closed, session.state.value.connection)
        }
    }
    @Test fun signalsAndMutationKindsCannotBypassTheSession() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val link = fake.links.receive(); recover(link)
        assertEquals(SubmissionStatus.Invalid, session.submit(ClientEvent.newBuilder().setHello(ConnectHello.getDefaultInstance()).build()).status)
        assertFalse(session.sendSignal(pause))
        assertTrue(session.sendSignal(ClientEvent.newBuilder().setReadiness(appljamkit.v1.Playback.Readiness.getDefaultInstance()).build()))
        session.close(); assertEquals(SubmissionStatus.NotReady, session.submit(pause).status)
        runCurrent(); job.join()
    }
    @Test fun staleCommandConfirmationCannotReportSuccess() = runTest {
        val fake = FakeStream(); val (session, job) = session(fake); val first = fake.links.receive(); recover(first)
        val command = session.submit(pause); runCurrent()
        first.events.send(envelope(version = 2).setCommandAccepted(CommandAccepted.newBuilder()
            .setRequestId(command.requestId).setThroughSequence(3).setStateVersion(2)).build()); runCurrent()
        assertEquals(CommandStatus.Uncertain, session.state.value.command!!.status)
        assertEquals(RoomConnection.Recovering, session.state.value.connection)
        session.close(); runCurrent(); job.join()
    }
    @Test fun closeInterruptsBackoffAndSingleUseIsEnforced() = runTest {
        val fake = FakeStream()
        val session = RoomSession(fake, "room", "host", nowNanos = { testScheduler.currentTime * 1_000_000 }, retryDelayMillis = { 2000 })
        val job = backgroundScope.launch { session.run() }; runCurrent()
        fake.links.receive().events.close(Status.UNAVAILABLE.asException()); runCurrent()
        assertEquals(RoomConnection.Reconnecting, session.state.value.connection)
        session.close(); runCurrent(); job.join()
        assertEquals(1, fake.count); assertEquals(RoomConnection.Closed, session.state.value.connection)
        assertThrows(IllegalStateException::class.java) { runBlocking { session.run() } }
    }
    @Test fun retryDelaysStayInsideCappedJitterWindows() {
        for (attempt in 1..32) repeat(20) {
            val cap = (100L shl (attempt - 1).coerceIn(0, 5)).coerceAtMost(2000)
            assertTrue(roomRetryDelayMillis(attempt) in cap / 2..cap)
        }
    }
}
