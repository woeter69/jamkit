@file:OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
package dev.jamkit.android.audio

import appljamkit.v1.Events.*
import appljamkit.v1.Playback.*
import appljamkit.v1.Playback.PlaybackStatus as RemoteStatus
import dev.jamkit.network.*
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test

class RoomPlaybackControllerTest {
    private fun TestScope.now() = 1_000_000_000L + testScheduler.currentTime * 1_000_000
    private fun TestScope.estimate(uncertainty: Long = 1) = ClockEstimate(1_000_000_000, 0, uncertainty, 0, 3, now(), now())
    private fun remote(status: RemoteStatus = RemoteStatus.PLAYBACK_STATUS_PREPARING, generation: Long = 1,
        track: String = DemoCatalog.tracks.first().id, reference: Long = 0, start: Long = 0, position: Long = 0, version: Long = 3): PlaybackState =
        PlaybackState.newBuilder().setClockId("clock").setRoomSessionId("session").setGeneration(generation).setTrackId(track)
            .setProvider("demo").setDurationMillis(30_000).setStatus(status).setReferenceServerElapsedNanos(reference)
            .setScheduledStartElapsedNanos(start).setPositionMillis(position).setStateVersion(version).build()
    private fun TestScope.room(playback: PlaybackState = remote()): RoomSessionState = RoomSessionState(connection = RoomConnection.Ready,
        room = RoomState.newBuilder().setClockId("clock").setRoomSessionId("session").setRoomId("room").setPlayback(playback).build(),
        clock = estimate(), clockSamples = 5)
    private class Connection(initial: RoomSessionState) : RoomPlaybackConnection {
        override val state = MutableStateFlow(initial)
        val signals = mutableListOf<ClientEvent>()
        var signalAccepted = true
        var resetGate: CompletableDeferred<Unit>? = null
        override suspend fun sendSignal(event: ClientEvent): Boolean { if (signalAccepted) signals.add(event); return signalAccepted }
        override suspend fun resampleClock() { resetGate?.await(); state.value = state.value.copy(clock = null, clockSamples = 0, clockRevision = state.value.clockRevision + 1, driftFeedback = null) }
        fun playback(playback: PlaybackState) { state.value = state.value.copy(room = state.value.room!!.toBuilder().setPlayback(playback).build()) }
    }
    private inner class Provider(private val scope: TestScope, var preparationDelay: Long = 0) : AudioProvider {
        override val state = MutableStateFlow(PlaybackSnapshot())
        override var capabilities = ProviderCapabilities(true, true)
        val preparations = mutableListOf<String>()
        val armed = mutableListOf<Pair<Long, Long>>()
        val played = mutableListOf<String>()
        val seeks = mutableListOf<Long>()
        var cancelled = 0
        var failPreparation = false
        private var start: Job? = null
        override fun search(query: String) = DemoCatalog.search(query)
        override fun resolve(id: String) = DemoCatalog.find(id)
        override suspend fun prepare(id: String) {
            preparations.add(id)
            state.value = PlaybackSnapshot(track = resolve(id), status = PlaybackStatus.Preparing, durationMillis = 30_000)
            try { delay(preparationDelay) } catch (error: CancellationException) { cancelled++; throw error }
            state.value = state.value.copy(status = if (failPreparation) PlaybackStatus.Failed else PlaybackStatus.Ready)
        }
        override fun playAt(elapsedRealtimeNanos: Long, positionMillis: Long) {
            armed.add(elapsedRealtimeNanos to positionMillis)
            start?.cancel()
            start = scope.backgroundScope.launch {
                delay(((elapsedRealtimeNanos - scope.now()).coerceAtLeast(0) + 999_999) / 1_000_000)
                played.add(state.value.track!!.id)
                state.value = state.value.copy(status = PlaybackStatus.Playing, positionMillis = positionMillis, observedElapsedNanos = scope.now())
            }
        }
        override fun pause() {
            start?.cancel()
            if (state.value.status == PlaybackStatus.Playing) state.value = state.value.copy(status = PlaybackStatus.Paused)
        }
        override fun seek(positionMillis: Long) { seeks.add(positionMillis); state.value = state.value.copy(positionMillis = positionMillis, observedElapsedNanos = scope.now()) }
        override fun close() { start?.cancel() }
    }
    private fun TestScope.start(connection: Connection, provider: Provider): Pair<RoomPlaybackController, Job> {
        val controller = RoomPlaybackController(connection, provider, { now() })
        val job = backgroundScope.launch { controller.run() }
        runCurrent()
        return controller to job
    }
    private suspend fun TestScope.stop(controller: RoomPlaybackController, job: Job) { controller.close(); runCurrent(); job.join() }

    @Test fun readinessWaitsForPreparationAndFiveFreshClockSamples() = runTest {
        val connection = Connection(room().copy(clock = null, clockSamples = 0))
        val provider = Provider(this, 200); val (controller, job) = start(connection, provider)
        assertEquals(SyncPlaybackPhase.Preparing, controller.state.value.phase)
        advanceTimeBy(250); runCurrent()
        assertTrue(connection.signals.isEmpty()); assertEquals(SyncPlaybackPhase.WaitingForClock, controller.state.value.phase)
        connection.state.value = connection.state.value.copy(clock = estimate(), clockSamples = 4); runCurrent()
        assertTrue(connection.signals.isEmpty())
        connection.state.value = connection.state.value.copy(clockSamples = 5); runCurrent()
        assertEquals(1, connection.signals.count { it.hasReadiness() }); assertEquals(200L, connection.signals.single().readiness.preparationMillis)
        assertEquals(SyncPlaybackPhase.WaitingForSchedule, controller.state.value.phase)
        stop(controller, job)
    }
    @Test fun scheduledStartMapsServerTimeAndPlayingTransitionDoesNotReprepareOrRearm() = runTest {
        val startMoment = 2_500_000_000L
        val scheduled = remote(RemoteStatus.PLAYBACK_STATUS_SCHEDULED, reference = startMoment, start = startMoment)
        val connection = Connection(room(scheduled)); val provider = Provider(this); val (controller, job) = start(connection, provider)
        assertEquals(listOf(1_500_000_000L to 0L), provider.armed)
        assertTrue(provider.played.isEmpty())
        advanceTimeBy(500); runCurrent()
        connection.playback(scheduled.toBuilder().setStatus(RemoteStatus.PLAYBACK_STATUS_PLAYING).setStateVersion(4).build()); runCurrent()
        advanceTimeBy(100); runCurrent()
        assertEquals(1, provider.preparations.size); assertEquals(1, provider.armed.size); assertEquals(1, provider.played.size)
        assertEquals(SyncPlaybackPhase.Playing, controller.state.value.phase)
        stop(controller, job)
    }
    @Test fun latePlayingSnapshotCatchesUpFromReferenceAndBasePosition() = runTest {
        val connection = Connection(room(remote(RemoteStatus.PLAYBACK_STATUS_PLAYING, reference = 500_000_000, position = 500)))
        val provider = Provider(this); val (controller, job) = start(connection, provider)
        assertEquals(now() to 2000L, provider.armed.single())
        assertEquals(2000L, provider.state.value.positionMillis)
        stop(controller, job)
    }
    @Test fun newGenerationCancelsSlowPreparationAndNeverReadiesOrStartsOldTrack() = runTest {
        val connection = Connection(room()); val provider = Provider(this, 500); val (controller, job) = start(connection, provider)
        advanceTimeBy(100); runCurrent()
        connection.playback(remote(generation = 2, track = DemoCatalog.tracks[1].id)); runCurrent()
        advanceTimeBy(600); runCurrent()
        assertEquals(1, provider.cancelled); assertEquals(DemoCatalog.tracks[1].id, provider.state.value.track!!.id)
        assertEquals(listOf(2L), connection.signals.filter { it.hasReadiness() }.map { it.readiness.generation })
        assertTrue(provider.played.isEmpty())
        stop(controller, job)
    }
    @Test fun pauseCancelsAnArmedStartAndRestoresServerPosition() = runTest {
        val connection = Connection(room(remote(RemoteStatus.PLAYBACK_STATUS_SCHEDULED, reference = 3_000_000_000, start = 3_000_000_000)))
        val provider = Provider(this); val (controller, job) = start(connection, provider)
        connection.playback(remote(RemoteStatus.PLAYBACK_STATUS_PAUSED, generation = 2, position = 5000)); runCurrent()
        advanceTimeBy(1500); runCurrent()
        assertTrue(provider.played.isEmpty()); assertEquals(5000L, provider.seeks.last())
        assertEquals(SyncPlaybackPhase.Paused, controller.state.value.phase)
        stop(controller, job)
    }
    @Test fun disconnectAndBackgroundCancelStartsAndForegroundNeedsFreshClock() = runTest {
        val p = remote(RemoteStatus.PLAYBACK_STATUS_SCHEDULED, reference = 3_000_000_000, start = 3_000_000_000)
        val connection = Connection(room(p)); val provider = Provider(this); val (controller, job) = start(connection, provider)
        controller.setForeground(false); runCurrent(); advanceTimeBy(1500); runCurrent()
        assertTrue(provider.played.isEmpty()); assertEquals(SyncPlaybackPhase.Background, controller.state.value.phase)
        controller.setForeground(true); runCurrent(); assertEquals(SyncPlaybackPhase.WaitingForClock, controller.state.value.phase)
        connection.state.value = connection.state.value.copy(clock = estimate(), clockSamples = 5); runCurrent()
        assertEquals(500L, provider.armed.last().second)
        connection.state.value = connection.state.value.copy(connection = RoomConnection.Reconnecting); runCurrent()
        assertEquals(SyncPlaybackPhase.Disconnected, controller.state.value.phase)
        assertNotEquals(PlaybackStatus.Playing, provider.state.value.status)
        stop(controller, job)
    }
    @Test fun staleClockPausesAndFreshSamplesRearmCatchupWithoutPreparingAgain() = runTest {
        val connection = Connection(room(remote(RemoteStatus.PLAYBACK_STATUS_PLAYING, reference = 2_000_000_000)))
        val provider = Provider(this); val (controller, job) = start(connection, provider)
        advanceTimeBy(10_200); runCurrent()
        assertEquals(SyncPlaybackPhase.WaitingForClock, controller.state.value.phase)
        assertNotEquals(PlaybackStatus.Playing, provider.state.value.status)
        connection.state.value = connection.state.value.copy(clock = estimate(), clockSamples = 5); runCurrent()
        assertEquals(1, provider.preparations.size); assertEquals(2, provider.armed.size)
        assertEquals(10200L, provider.armed.last().second)
        stop(controller, job)
    }
    @Test fun unsupportedProviderDurationCapabilitiesAndPreparationFailureCannotReady() = runTest {
        for (mode in 0..3) {
            val p = when (mode) { 0 -> remote().toBuilder().setProvider("apple").build(); 1 -> remote().toBuilder().setDurationMillis(1).build(); else -> remote() }
            val connection = Connection(room(p)); val provider = Provider(this)
            if (mode == 2) provider.capabilities = ProviderCapabilities(false, false)
            if (mode == 3) provider.failPreparation = true
            val (controller, job) = start(connection, provider)
            assertEquals(SyncPlaybackPhase.Failed, controller.state.value.phase)
            assertTrue(connection.signals.isEmpty()); assertTrue(provider.armed.isEmpty())
            stop(controller, job)
        }
    }
    @Test fun uncertainClockAndSignalQueueFailureStopReadiness() = runTest {
        val connection = Connection(room().copy(clock = estimate(60_000_000)))
        val provider = Provider(this); val (controller, job) = start(connection, provider)
        assertEquals(SyncPlaybackPhase.WaitingForClock, controller.state.value.phase); assertTrue(connection.signals.isEmpty())
        connection.signalAccepted = false
        connection.state.value = connection.state.value.copy(clock = estimate()); runCurrent()
        assertEquals(SyncPlaybackFailure.SignalQueue, controller.state.value.failure)
        stop(controller, job)
    }
    @Test fun driftUsesObservationTimestampAndRejectsOldProviderFrames() = runTest {
        val connection = Connection(room(remote(RemoteStatus.PLAYBACK_STATUS_PLAYING, reference = 2_000_000_000)))
        val provider = Provider(this); val (controller, job) = start(connection, provider)
        advanceTimeBy(100); runCurrent()
        val report = connection.signals.first { it.hasDrift() }.drift
        assertEquals(2_000_000_000L, report.observedServerElapsedNanos)
        assertEquals(3L, report.playbackStateVersion)
        advanceTimeBy(1500); runCurrent()
        assertEquals(1, connection.signals.count { it.hasDrift() })
        provider.state.value = provider.state.value.copy(positionMillis = 1600, observedElapsedNanos = now())
        advanceTimeBy(100); runCurrent()
        assertEquals(2, connection.signals.count { it.hasDrift() })
        stop(controller, job)
    }
    @Test fun correctionsRequireCurrentVersionFreshObservationAndCooldown() = runTest {
        val p = remote(RemoteStatus.PLAYBACK_STATUS_PLAYING, reference = 2_000_000_000)
        val connection = Connection(room(p)); val provider = Provider(this); val (controller, job) = start(connection, provider)
        fun feedback(version: Long, count: Long, observation: Long = now() + 1_000_000_000) {
            connection.state.value = connection.state.value.copy(driftFeedback = DriftFeedback(DriftAssessment.newBuilder()
                .setAction(DriftAction.DRIFT_ACTION_SUGGEST_SEEK).setPlaybackStateVersion(version).setCorrectionCount(count)
                .setObservedServerElapsedNanos(observation).build(), now()))
        }
        feedback(2, 1); advanceTimeBy(100); runCurrent(); assertTrue(provider.seeks.isEmpty())
        feedback(3, 1); advanceTimeBy(100); runCurrent(); assertEquals(listOf(200L), provider.seeks)
        feedback(3, 2); advanceTimeBy(100); runCurrent(); assertEquals(1, provider.seeks.size)
        advanceTimeBy(5000); runCurrent()
        feedback(3, 3, observation = 1); advanceTimeBy(100); runCurrent(); assertEquals(1, provider.seeks.size)
        feedback(3, 4); advanceTimeBy(100); runCurrent(); assertEquals(2, provider.seeks.size)
        assertEquals(2L, controller.state.value.corrections)
        stop(controller, job)
    }
    @Test fun endAndCloseReleasePendingStartsWithoutSendingPlayCommands() = runTest {
        val connection = Connection(room(remote(RemoteStatus.PLAYBACK_STATUS_SCHEDULED, reference = 3_000_000_000, start = 3_000_000_000)))
        val provider = Provider(this); val (controller, job) = start(connection, provider)
        connection.playback(remote(RemoteStatus.PLAYBACK_STATUS_ENDED, position = 30000)); runCurrent()
        advanceTimeBy(1500); runCurrent(); assertTrue(provider.played.isEmpty())
        assertEquals(SyncPlaybackPhase.Ended, controller.state.value.phase)
        assertTrue(connection.signals.none { it.hasPlay() })
        stop(controller, job); assertEquals(SyncPlaybackPhase.Closed, controller.state.value.phase)
    }
    @Test fun networkChangeImmediatelyCancelsArmedStartWhileClockResetIsSuspended() = runTest {
        val moment = estimate().serverTime(now() + 500_000_000)
        val connection = Connection(room(remote(RemoteStatus.PLAYBACK_STATUS_SCHEDULED, start = moment, reference = moment)))
        val provider = Provider(this); val (controller, job) = start(connection, provider)
        assertEquals(1, provider.armed.size); assertTrue(provider.played.isEmpty())
        val gate = CompletableDeferred<Unit>(); connection.resetGate = gate
        val change = backgroundScope.launch { controller.networkChanged() }; runCurrent()
        advanceTimeBy(1000); runCurrent()
        assertTrue(provider.played.isEmpty()); assertEquals(1, provider.armed.size)
        assertEquals(SyncPlaybackPhase.WaitingForClock, controller.state.value.phase)
        gate.complete(Unit); runCurrent(); change.join()
        assertEquals(0, connection.state.value.clockSamples)
        connection.state.value = connection.state.value.copy(clock = estimate(), clockSamples = 4); runCurrent()
        assertTrue(provider.played.isEmpty())
        connection.state.value = connection.state.value.copy(clockSamples = 5); runCurrent()
        assertEquals(2, provider.armed.size)
        assertEquals(1, provider.played.size)
        assertTrue(connection.signals.none { it.hasPlay() || it.hasPause() || it.hasSeek() || it.hasQueue() })
        stop(controller, job)
    }
    @Test fun overlappingTimingInvalidationsWaitForEveryClockReset() = runTest {
        val connection = Connection(room(remote(RemoteStatus.PLAYBACK_STATUS_PLAYING, reference = now())))
        val provider = Provider(this); val (controller, job) = start(connection, provider)
        assertEquals(1, provider.played.size)
        val first = CompletableDeferred<Unit>(); connection.resetGate = first
        val a = backgroundScope.launch { controller.networkChanged() }; runCurrent()
        val second = CompletableDeferred<Unit>(); connection.resetGate = second
        val b = backgroundScope.launch { controller.resume() }; runCurrent()
        first.complete(Unit); runCurrent(); a.join()
        connection.state.value = connection.state.value.copy(clock = estimate(), clockSamples = 5); runCurrent()
        advanceTimeBy(500); runCurrent(); assertEquals(1, provider.played.size)
        second.complete(Unit); runCurrent(); b.join()
        connection.state.value = connection.state.value.copy(clock = estimate(), clockSamples = 5); runCurrent()
        assertEquals(2, provider.played.size)
        stop(controller, job)
    }
    @Test fun networkInvalidationDuringBackgroundCannotStartPlaybackUntilForegroundAndCalibration() = runTest {
        val connection = Connection(room(remote(RemoteStatus.PLAYBACK_STATUS_PLAYING, reference = now())))
        val provider = Provider(this); val (controller, job) = start(connection, provider)
        controller.setForeground(false); runCurrent(); controller.networkChanged(); runCurrent()
        connection.state.value = connection.state.value.copy(clock = estimate(), clockSamples = 5); runCurrent()
        assertEquals(1, provider.played.size); assertEquals(SyncPlaybackPhase.Background, controller.state.value.phase)
        controller.setForeground(true); runCurrent()
        assertEquals(1, provider.played.size)
        connection.state.value = connection.state.value.copy(clock = estimate(), clockSamples = 5); runCurrent()
        assertEquals(2, provider.played.size)
        stop(controller, job)
    }

}
