package dev.jamkit.android.audio

import appljamkit.v1.Events.ClientEvent
import appljamkit.v1.Playback.DriftAction
import appljamkit.v1.Playback.DriftReport
import appljamkit.v1.Playback.PlaybackState
import appljamkit.v1.Playback.PlaybackStatus as RoomPlaybackStatus
import appljamkit.v1.Playback.Readiness
import dev.jamkit.network.*
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*

enum class SyncPlaybackPhase { Disconnected, Background, Idle, Preparing, WaitingForClock, WaitingForSchedule, Armed, Playing, Paused, Ended, Failed, Closed }
enum class SyncPlaybackFailure { UnsupportedTrack, UnsupportedCapability, Preparation, Provider, Timing, SignalQueue }
data class SyncPlaybackState(
    val phase: SyncPlaybackPhase = SyncPlaybackPhase.Disconnected,
    val generation: Long = 0,
    val failure: SyncPlaybackFailure? = null,
    val preparationMillis: Long = 0,
    val corrections: Long = 0,
)
private class PlaybackSyncException(val failure: SyncPlaybackFailure) : Exception(failure.name)

/** Run on the provider's owning dispatcher. The provider is exclusively owned while run() is active. */
class RoomPlaybackController(
    private val connection: RoomPlaybackConnection,
    private val provider: AudioProvider,
    private val nowNanos: () -> Long,
    private val maximumUncertaintyNanos: Long = 50_000_000,
) : AutoCloseable {
    init { require(maximumUncertaintyNanos in 1..100_000_000) }
    private val mutable = MutableStateFlow(SyncPlaybackState())
    val state = mutable.asStateFlow()
    private val foreground = MutableStateFlow(true)
    private val localRevision = MutableStateFlow(0L)
    private val timingChanges = MutableStateFlow(0)
    private val stop = CompletableDeferred<Unit>()
    private val started = AtomicBoolean()
    private var prepared: Identity? = null
    private data class Identity(val clock: String, val session: String, val generation: Long, val track: String, val provider: String, val duration: Long)
    private data class Desired(val connection: RoomConnection, val foreground: Boolean, val identity: Identity?, val mode: String, val clockRevision: Long, val localRevision: Long, val timingBlocked: Boolean)

    suspend fun setForeground(value: Boolean) {
        if (stop.isCompleted) return
        if (foreground.value != value) {
            if (!value) { foreground.value = false; provider.pause(); connection.resampleClock() }
            else { connection.resampleClock(); foreground.value = true }
        }
    }
    /** Explicit retry/catchup after a local failure; never sends a room play command. */
    suspend fun resume() = invalidateTiming()
    /** Owner-dispatcher barrier: cancel armed output before any potentially suspended clock reset. */
    suspend fun networkChanged() = invalidateTiming()
    private suspend fun invalidateTiming() {
        if (stop.isCompleted) return
        timingChanges.value++
        localRevision.value++
        try { provider.pause(); connection.resampleClock() }
        finally { timingChanges.value-- }
    }
    override fun close() { stop.complete(Unit) }

    suspend fun run() {
        check(started.compareAndSet(false, true)) { "RoomPlaybackController is single-use" }
        try {
            coroutineScope {
                if (stop.isCompleted) return@coroutineScope
                val work = launch {
                    combine(connection.state, foreground, localRevision, timingChanges) { session, active, revision, changes -> desired(session, active, revision, changes > 0) }
                        .distinctUntilChanged().collectLatest { target ->
                            provider.pause() // Also cancels a previously armed start before any generation change.
                            try { apply(target) }
                            catch (cancelled: CancellationException) { throw cancelled }
                            catch (error: Exception) {
                                provider.pause()
                                mutable.value = mutable.value.copy(phase = SyncPlaybackPhase.Failed,
                                    failure = (error as? PlaybackSyncException)?.failure ?: SyncPlaybackFailure.Provider)
                            }
                        }
                }
                val stopper = launch { stop.await(); work.cancel() }
                try { work.join() } finally { stopper.cancel() }
            }
        } finally {
            withContext(NonCancellable) {
                provider.pause()
                mutable.value = mutable.value.copy(phase = SyncPlaybackPhase.Closed)
            }
        }
    }
    private fun desired(session: RoomSessionState, active: Boolean, revision: Long, timingBlocked: Boolean): Desired {
        val room = session.room
        val p = room?.playback
        val identity = if (room == null || p == null || p.trackId.isEmpty()) null else Identity(room.clockId, room.roomSessionId, p.generation, p.trackId, p.provider, p.durationMillis)
        val mode = when (p?.status) {
            RoomPlaybackStatus.PLAYBACK_STATUS_PREPARING, RoomPlaybackStatus.PLAYBACK_STATUS_SCHEDULED, RoomPlaybackStatus.PLAYBACK_STATUS_PLAYING -> "active"
            RoomPlaybackStatus.PLAYBACK_STATUS_PAUSED -> "paused"
            RoomPlaybackStatus.PLAYBACK_STATUS_ENDED -> "ended"
            else -> "idle"
        }
        return Desired(session.connection, active, identity, mode, session.clockRevision, revision, timingBlocked)
    }
    private suspend fun apply(target: Desired) {
        val identity = target.identity
        mutable.value = mutable.value.copy(generation = identity?.generation ?: 0, failure = null)
        if (!target.foreground) { phase(SyncPlaybackPhase.Background); return }
        if (target.connection != RoomConnection.Ready) { phase(SyncPlaybackPhase.Disconnected); return }
        if (target.timingBlocked) { phase(SyncPlaybackPhase.WaitingForClock); return }
        if (!isCurrent(target)) return
        if (identity == null || target.mode == "idle") { phase(SyncPlaybackPhase.Idle); return }
        if (target.mode == "ended") {
            if (prepared == identity && provider.capabilities.seeking) provider.seek(provider.state.value.durationMillis)
            phase(SyncPlaybackPhase.Ended); return
        }
        if (identity.provider != "demo") throw PlaybackSyncException(SyncPlaybackFailure.UnsupportedTrack)
        val metadata = try { provider.resolve(identity.track) } catch (_: Exception) { throw PlaybackSyncException(SyncPlaybackFailure.UnsupportedTrack) }
        if (metadata.provider != "demo" || (identity.duration > 0 && identity.duration != metadata.durationMillis))
            throw PlaybackSyncException(SyncPlaybackFailure.UnsupportedTrack)
        if (!provider.capabilities.seeking || !provider.capabilities.bestEffortDeadline)
            throw PlaybackSyncException(SyncPlaybackFailure.UnsupportedCapability)
        if (!isCurrent(target)) return
        val current = provider.state.value
        if (prepared != identity || current.track?.id != identity.track || current.status !in setOf(PlaybackStatus.Ready, PlaybackStatus.Paused, PlaybackStatus.Playing, PlaybackStatus.Ended)) {
            prepared = null
            phase(SyncPlaybackPhase.Preparing)
            val began = nowNanos()
            try { withTimeout(10_000) { provider.prepare(identity.track) } }
            catch (cancelled: TimeoutCancellationException) { throw PlaybackSyncException(SyncPlaybackFailure.Preparation) }
            currentCoroutineContext().ensureActive()
            if (!isCurrent(target)) return
            val after = provider.state.value
            if (after.track?.id != identity.track || after.status !in setOf(PlaybackStatus.Ready, PlaybackStatus.Paused))
                throw PlaybackSyncException(SyncPlaybackFailure.Preparation)
            mutable.value = mutable.value.copy(preparationMillis = ((nowNanos() - began).coerceAtLeast(0)) / 1_000_000)
            prepared = identity
        }
        if (!isCurrent(target)) return
        if (target.mode == "paused") {
            provider.seek(currentPlayback(identity).positionMillis.coerceIn(0, metadata.durationMillis))
            phase(SyncPlaybackPhase.Paused); return
        }
        phase(SyncPlaybackPhase.WaitingForClock)
        awaitClock(identity)
        if (!isCurrent(target)) return
        if (currentPlayback(identity).status == RoomPlaybackStatus.PLAYBACK_STATUS_PREPARING) {
            val ready = ClientEvent.newBuilder().setReadiness(Readiness.newBuilder().setGeneration(identity.generation)
                .setReady(true).setPreparationMillis(mutable.value.preparationMillis)).build()
            if (!connection.sendSignal(ready)) throw PlaybackSyncException(SyncPlaybackFailure.SignalQueue)
        }
        phase(SyncPlaybackPhase.WaitingForSchedule)
        connection.state.first { session -> matches(session, identity) && session.room!!.playback.status in setOf(
            RoomPlaybackStatus.PLAYBACK_STATUS_SCHEDULED, RoomPlaybackStatus.PLAYBACK_STATUS_PLAYING) }
        var armed = false
        var lastReport: Long? = null
        var lastObservation = Long.MIN_VALUE
        var lastFeedback: Pair<Long, Long>? = null
        var lastSeek: Long? = null
        while (currentCoroutineContext().isActive) {
            if (!isCurrent(target)) return
            val session = connection.state.value
            val now = nowNanos()
            val estimate = usableClock(session, now)
            if (estimate == null) {
                provider.pause(); phase(SyncPlaybackPhase.WaitingForClock); armed = false
                awaitClock(identity)
                continue
            }
            val remote = currentPlayback(identity)
            if (remote.status !in setOf(RoomPlaybackStatus.PLAYBACK_STATUS_SCHEDULED, RoomPlaybackStatus.PLAYBACK_STATUS_PLAYING)) {
                provider.pause(); return
            }
            if (!armed) {
                val deadline = if (remote.status == RoomPlaybackStatus.PLAYBACK_STATUS_SCHEDULED)
                    estimate.localTime(remote.scheduledStartElapsedNanos) else now
                val scheduled = deadline > now
                if (scheduled && Math.subtractExact(deadline, now) > 30_000_000_000) throw PlaybackSyncException(SyncPlaybackFailure.Timing)
                val position = if (scheduled) remote.positionMillis else expectedPosition(remote, estimate.serverTime(now), metadata.durationMillis)
                currentCoroutineContext().ensureActive()
                if (!isCurrent(target)) return
                provider.playAt(if (scheduled) deadline else now, position)
                armed = true
                phase(SyncPlaybackPhase.Armed)
            }
            val local = provider.state.value
            when (local.status) {
                PlaybackStatus.Failed -> throw PlaybackSyncException(SyncPlaybackFailure.Provider)
                PlaybackStatus.Playing -> phase(SyncPlaybackPhase.Playing)
                PlaybackStatus.Paused -> phase(SyncPlaybackPhase.Paused)
                PlaybackStatus.Ended -> phase(SyncPlaybackPhase.Ended)
                else -> Unit
            }
            val observation = local.observedElapsedNanos
            if (remote.status == RoomPlaybackStatus.PLAYBACK_STATUS_PLAYING && local.status == PlaybackStatus.Playing && observation != null &&
                observation > lastObservation && now >= observation && now - observation <= 500_000_000 &&
                (lastReport == null || now - lastReport >= 1_000_000_000)) {
                val observedServer = estimate.serverTime(observation)
                val report = ClientEvent.newBuilder().setDrift(DriftReport.newBuilder().setReportedPositionMillis(local.positionMillis)
                    .setObservedServerElapsedNanos(observedServer).setPlaybackStateVersion(remote.stateVersion)
                    .setClockUncertaintyNanos(estimate.uncertaintyForObservation(observation, now)).setCanSeek(provider.capabilities.seeking)).build()
                if (!connection.sendSignal(report)) throw PlaybackSyncException(SyncPlaybackFailure.SignalQueue)
                lastReport = now; lastObservation = observation
            }
            if (!isCurrent(target)) return
            session.driftFeedback?.let { feedback ->
                val assessment = feedback.assessment
                val feedbackKey = assessment.playbackStateVersion to assessment.correctionCount
                if (feedbackKey != lastFeedback) {
                    lastFeedback = feedbackKey
                    if (assessment.action == DriftAction.DRIFT_ACTION_SUGGEST_SEEK && assessment.playbackStateVersion == remote.stateVersion &&
                        remote.status == RoomPlaybackStatus.PLAYBACK_STATUS_PLAYING && local.status == PlaybackStatus.Playing &&
                        now >= feedback.receivedNanos && now - feedback.receivedNanos <= 1_000_000_000 &&
                        assessment.observedServerElapsedNanos > 0 && estimate.serverTime(now) >= assessment.observedServerElapsedNanos &&
                        estimate.serverTime(now) - assessment.observedServerElapsedNanos <= 1_000_000_000 &&
                        (lastSeek == null || now - lastSeek!! >= 5_000_000_000) && matches(connection.state.value, identity) &&
                        connection.state.value.room!!.playback.stateVersion == remote.stateVersion) {
                        provider.seek(expectedPosition(remote, estimate.serverTime(now), metadata.durationMillis))
                        lastSeek = now
                        mutable.value = mutable.value.copy(corrections = mutable.value.corrections + 1)
                    }
                }
            }
            delay(100)
        }
    }
    private fun isCurrent(target: Desired): Boolean = !stop.isCompleted && timingChanges.value == 0 &&
        foreground.value == target.foreground && localRevision.value == target.localRevision &&
        connection.state.value.clockRevision == target.clockRevision && connection.state.value.connection == target.connection &&
        (target.identity == null || matches(connection.state.value, target.identity))
    private fun currentPlayback(identity: Identity): PlaybackState {
        val session = connection.state.value
        if (!matches(session, identity)) throw PlaybackSyncException(SyncPlaybackFailure.Timing)
        return session.room!!.playback
    }
    private fun matches(session: RoomSessionState, identity: Identity): Boolean {
        val room = session.room ?: return false
        return session.connection == RoomConnection.Ready && room.clockId == identity.clock && room.roomSessionId == identity.session &&
            room.playback.generation == identity.generation && room.playback.trackId == identity.track
    }
    private suspend fun awaitClock(identity: Identity) {
        connection.state.first { matches(it, identity) && usableClock(it, nowNanos()) != null }
    }
    private fun usableClock(session: RoomSessionState, now: Long): ClockEstimate? {
        val clock = session.clock ?: return null
        return try { if (session.clockSamples >= 5 && clock.freshAt(now) && clock.uncertaintyAt(now) <= maximumUncertaintyNanos) clock else null }
        catch (_: Exception) { null }
    }
    private fun expectedPosition(remote: PlaybackState, serverNow: Long, duration: Long): Long {
        val progressed = if (serverNow > remote.referenceServerElapsedNanos) (serverNow - remote.referenceServerElapsedNanos) / 1_000_000 else 0
        return Math.addExact(remote.positionMillis, progressed).coerceIn(0, duration)
    }
    private fun phase(value: SyncPlaybackPhase) { mutable.value = mutable.value.copy(phase = value) }
}
