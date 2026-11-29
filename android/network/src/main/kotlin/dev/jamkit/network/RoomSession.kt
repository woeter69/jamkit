package dev.jamkit.network

import appljamkit.v1.Events.*
import appljamkit.v1.Clock.ClockProbe
import appljamkit.v1.Playback.DriftAssessment
import io.grpc.Status
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlin.random.Random

interface RoomPlaybackConnection {
    val state: StateFlow<RoomSessionState>
    suspend fun sendSignal(event: ClientEvent): Boolean
    suspend fun resampleClock()
}
data class DriftFeedback(val assessment: DriftAssessment, val receivedNanos: Long)

fun interface RoomStream { fun connect(events: Flow<ClientEvent>): Flow<ServerEvent> }
enum class RoomConnection { Idle, Connecting, Recovering, Ready, Reconnecting, WaitingForRetry, Closed, Ended, Failed }
enum class RoomFailure { Authentication, Permission, RoomUnavailable, Protocol, Timeout, OutgoingFull, Transport, RetryLimit }
enum class CommandStatus { Pending, Accepted, Rejected, Uncertain }
data class CommandOutcome(val requestId: String, val status: CommandStatus, val errorCode: String? = null)
data class RoomSessionState(
    val connection: RoomConnection = RoomConnection.Idle,
    val room: RoomState? = null,
    val reconnects: Int = 0,
    val retryRounds: Long = 0,
    val failure: RoomFailure? = null,
    val command: CommandOutcome? = null,
    val latestPrivateEvent: ServerEvent? = null,
    val clock: ClockEstimate? = null,
    val clockSamples: Int = 0,
    val clockRevision: Long = 0,
    val driftFeedback: DriftFeedback? = null,
)
enum class SubmissionStatus { Submitted, NotReady, Busy, Uncertain, Invalid, OutgoingFull }
data class CommandSubmission(val status: SubmissionStatus, val requestId: String? = null)
data class RoomSessionConfig(
    val clockSampling: Boolean = true,
    val maxReconnects: Int = 8,
    val outgoingCapacity: Int = 32,
    val recoveryTimeoutMillis: Long = 10_000,
    val silenceTimeoutMillis: Long = 15_000,
    val commandTimeoutMillis: Long = 10_000,
    val heartbeatMillis: Long = 5_000,
) {
    init {
        require(maxReconnects in 0..32 && outgoingCapacity in 1..128)
        require(recoveryTimeoutMillis in 100..60_000 && silenceTimeoutMillis in 100..60_000 &&
            commandTimeoutMillis in 100..60_000 && heartbeatMillis in 25..30_000 && heartbeatMillis < silenceTimeoutMillis)
    }
}
private class RoomSessionFault(val failure: RoomFailure) : Exception(failure.name)

/** Single-use session. Launch run() in a lifecycle-owned scope and close/cancel it when leaving. */
class RoomSession(
    private val transport: RoomStream,
    private val roomId: String,
    private val participantId: String,
    private val config: RoomSessionConfig = RoomSessionConfig(),
    private val nowNanos: () -> Long = System::nanoTime,
    private val retryDelayMillis: (Int) -> Long = ::roomRetryDelayMillis,
) : AutoCloseable, RoomPlaybackConnection {
    init { require(roomId.isNotEmpty() && participantId.isNotEmpty() && roomId.length <= 128 && participantId.length <= 128) }
    private val mutex = Mutex()
    private val clockWindow = ClockWindow()
    private val started = AtomicBoolean()
    private val stop = CompletableDeferred<Unit>()
    private val retryRequests = Channel<Unit>(1)
    private val mutable = MutableStateFlow(RoomSessionState())
    override val state = mutable.asStateFlow()
    private var outgoing: Channel<ClientEvent>? = null
    private var replica: RoomReplica? = null
    private var pending: Pending? = null
    private var confirmed: CursorFloor? = null
    private data class CursorFloor(val clock: String, val session: String, val sequence: Long, val version: Long)
    private data class Pending(val id: String, val sentAt: Long, val sequence: Long, val version: Long, var accepted: CommandAccepted? = null)

    suspend fun run() {
        check(started.compareAndSet(false, true)) { "RoomSession is single-use" }
        try {
            coroutineScope {
                if (stop.isCompleted) return@coroutineScope
                val work = launch { connectLoop() }
                val stopper = launch { stop.await(); work.cancel() }
                try { work.join() } finally { stopper.cancel() }
            }
        } finally {
            withContext(NonCancellable) {
                mutex.withLock {
                    abandonPending()
                    retryRequests.cancel()
                    outgoing?.cancel(); outgoing = null
                    if (mutable.value.connection !in setOf(RoomConnection.Failed, RoomConnection.Ended))
                        mutable.value = mutable.value.copy(connection = RoomConnection.Closed, clock = null, clockSamples = 0)
                }
            }
        }
    }
    override fun close() { stop.complete(Unit) }

    /** One explicit new bounded round, preserving replica/confirmation/uncertainty state. */
    suspend fun retryConnection(): Boolean = mutex.withLock {
        if (stop.isCompleted || mutable.value.connection != RoomConnection.WaitingForRetry) return@withLock false
        if (!retryRequests.trySend(Unit).isSuccess) return@withLock false
        mutable.value = mutable.value.copy(connection = RoomConnection.Reconnecting, failure = null,
            retryRounds = mutable.value.retryRounds + 1)
        true
    }

    suspend fun submit(command: ClientEvent): CommandSubmission = mutex.withLock {
        if (stop.isCompleted || mutable.value.connection != RoomConnection.Ready) return@withLock CommandSubmission(SubmissionStatus.NotReady)
        if (mutable.value.command?.status == CommandStatus.Uncertain) return@withLock CommandSubmission(SubmissionStatus.Uncertain)
        if (pending != null) return@withLock CommandSubmission(SubmissionStatus.Busy)
        if (command.payloadCase !in mutations || command.serializedSize > 60 * 1024) return@withLock CommandSubmission(SubmissionStatus.Invalid)
        val id = UUID.randomUUID().toString()
        val stamped = replica!!.stamp(command.toBuilder().setRequestId(id).build())
        if (outgoing?.trySend(stamped)?.isSuccess != true) return@withLock CommandSubmission(SubmissionStatus.OutgoingFull)
        pending = Pending(id, nowNanos(), replica!!.room!!.lastSequence, replica!!.room!!.stateVersion)
        mutable.value = mutable.value.copy(command = CommandOutcome(id, CommandStatus.Pending))
        CommandSubmission(SubmissionStatus.Submitted, id)
    }
    /** A new explicit decision after inspecting the recovered room; never replays the uncertain command. */
    suspend fun acknowledgeUncertain(requestId: String): Boolean = mutex.withLock {
        val command = mutable.value.command
        if (stop.isCompleted || mutable.value.connection != RoomConnection.Ready || command?.status != CommandStatus.Uncertain || command.requestId != requestId) false
        else { mutable.value = mutable.value.copy(command = null); true }
    }
    /** Clock/readiness/drift signals are generation-specific and are discarded across reconnects. */
    override suspend fun sendSignal(event: ClientEvent): Boolean = mutex.withLock {
        if (stop.isCompleted || mutable.value.connection != RoomConnection.Ready || (config.clockSampling && event.hasClockProbe()) || event.payloadCase !in signals || event.serializedSize > 60 * 1024) false
        else outgoing?.trySend(replica!!.stamp(event.toBuilder().clearRequestId().build()))?.isSuccess == true
    }
    /** Drops timing samples and pending probes without replaying room commands. */
    override suspend fun resampleClock() = mutex.withLock {
        clockWindow.reset(mutable.value.room?.clockId.orEmpty())
        mutable.value = mutable.value.copy(clock = null, clockSamples = 0, clockRevision = mutable.value.clockRevision + 1, driftFeedback = null)
    }
    private suspend fun connectLoop() {
        var roundReconnects = 0
        var totalReconnects = 0
        while (currentCoroutineContext().isActive && !stop.isCompleted) {
            mutex.withLock { mutable.value = mutable.value.copy(connection = if (totalReconnects == 0) RoomConnection.Connecting else RoomConnection.Reconnecting, reconnects = totalReconnects) }
            if (roundReconnects > 0) delay(retryDelayMillis(roundReconnects).coerceIn(0, 2_000))
            try { attempt(); return }
            catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) {
                val failure = classify(error)
                mutex.withLock {
                    abandonPending()
                    mutable.value = mutable.value.copy(connection = RoomConnection.Reconnecting, failure = failure, latestPrivateEvent = null,
                        clock = null, clockSamples = 0, driftFeedback = null)
                }
                if (!retryable(error)) {
                    mutex.withLock { mutable.value = mutable.value.copy(connection = RoomConnection.Failed, failure = failure) }
                    return
                }
                if (roundReconnects >= config.maxReconnects) {
                    val resumable = failure in setOf(RoomFailure.Transport, RoomFailure.Timeout, RoomFailure.OutgoingFull)
                    mutex.withLock { mutable.value = mutable.value.copy(connection = if (resumable) RoomConnection.WaitingForRetry else RoomConnection.Failed,
                        failure = RoomFailure.RetryLimit) }
                    if (!resumable) return
                    retryRequests.receive()
                    currentCoroutineContext().ensureActive()
                    roundReconnects = 0
                } else roundReconnects++
                totalReconnects = (totalReconnects.toLong() + 1).coerceAtMost(Int.MAX_VALUE.toLong()).toInt()
            }
        }
    }
    private suspend fun attempt() = coroutineScope {
        val queue = Channel<ClientEvent>(config.outgoingCapacity)
        val binding = RoomReplica(roomId)
        val began = nowNanos()
        var lastEvent = began
        var lastProbe = began
        var lastClockUpdate = began
        mutex.withLock {
            val known = mutable.value.room
            queue.trySend(ClientEvent.newBuilder().setHello(ConnectHello.newBuilder().setRoomId(roomId).setParticipantId(participantId)
                .setUseElapsedTime(true).setCommandResults(true).setLastSeenSequence(known?.lastSequence ?: 0)
                .setKnownClockId(known?.clockId.orEmpty()).setKnownRoomSessionId(known?.roomSessionId.orEmpty())).build()).getOrThrow()
            outgoing = queue; replica = binding
            clockWindow.reset("")
            mutable.value = mutable.value.copy(connection = RoomConnection.Recovering, latestPrivateEvent = null,
                clock = null, clockSamples = 0, clockRevision = mutable.value.clockRevision + 1, driftFeedback = null)
        }
        val heartbeat = launch {
            while (isActive) {
                delay(config.heartbeatMillis)
                mutex.withLock {
                    if (!binding.recovering && !binding.ended && !queue.trySend(binding.stamp(ClientEvent.newBuilder().setHeartbeat(Heartbeat.getDefaultInstance()).build())).isSuccess)
                        throw RoomSessionFault(RoomFailure.OutgoingFull)
                }
            }
        }
        val watchdog = launch {
            while (isActive) {
                delay(25)
                mutex.withLock {
                    val now = nowNanos()
                    if (now < lastEvent || now < began || elapsedMillis(now, lastEvent) >= config.silenceTimeoutMillis ||
                        (binding.recovering && elapsedMillis(now, began) >= config.recoveryTimeoutMillis) ||
                        pending?.let { elapsedMillis(now, it.sentAt) >= config.commandTimeoutMillis } == true)
                        throw RoomSessionFault(RoomFailure.Timeout)
                    if (config.clockSampling && !binding.recovering && !binding.ended) {
                        try {
                            if (clockWindow.canProbe(now) && (mutable.value.clockSamples < 5 || now - lastProbe >= 1_000_000_000)) {
                                enqueueProbe(queue, binding, now)
                                lastProbe = now
                            }
                            if (now - lastClockUpdate >= 250_000_000) {
                                mutable.value = mutable.value.copy(clock = clockWindow.estimate(now), clockSamples = clockWindow.freshCount(now))
                                lastClockUpdate = now
                            }
                        } catch (error: RoomSessionFault) { throw error }
                        catch (_: Exception) { throw RoomSessionFault(RoomFailure.Protocol) }
                    }
                }
            }
        }
        try {
            transport.connect(queue.receiveAsFlow()).collect { event ->
                mutex.withLock {
                    val applied = try {
                        if (event.hasSnapshot()) validateRecoveryFloor(event.snapshot)
                        binding.apply(event)
                    } catch (error: RoomProtocolException) {
                        outgoing = null
                        queue.cancel()
                        mutable.value = mutable.value.copy(connection = RoomConnection.Reconnecting, failure = RoomFailure.Protocol)
                        throw error
                    }
                    if (!applied) return@withLock
                    lastEvent = nowNanos()
                    if (event.hasSnapshot()) clockWindow.reset(event.clockId)
                    if (config.clockSampling && event.hasClockReply()) {
                        try { clockWindow.accept(event.clockId, event.clockReply, lastEvent) }
                        catch (_: Exception) { throw RoomProtocolException("Invalid clock reply") }
                    }
                    var next = mutable.value.copy(room = binding.room,
                        connection = if (binding.ended) RoomConnection.Ended else if (binding.recovering) RoomConnection.Recovering else RoomConnection.Ready,
                        failure = null)
                    if (event.sequence == 0L) next = next.copy(latestPrivateEvent = event)
                    if (event.hasDriftAssessment()) next = next.copy(driftFeedback = DriftFeedback(event.driftAssessment, lastEvent))
                    if (event.hasError() && event.error.requestId == pending?.id) {
                        if (pending!!.accepted != null) throw RoomProtocolException("Rejection contradicts a confirmed command")
                        next = next.copy(command = CommandOutcome(pending!!.id, CommandStatus.Rejected, event.error.code)); pending = null
                    }
                    if (event.hasCommandAccepted() && event.commandAccepted.requestId == pending?.id) {
                        val ack = event.commandAccepted
                        val p = pending!!
                        if (unsignedCompare(ack.throughSequence, p.sequence) < 0 || unsignedCompare(ack.stateVersion, p.version) < 0)
                            throw RoomProtocolException("Command confirmation regressed")
                        p.accepted?.let { known ->
                            if (unsignedCompare(ack.throughSequence, known.throughSequence) < 0 || unsignedCompare(ack.stateVersion, known.stateVersion) < 0)
                                throw RoomProtocolException("Command confirmation regressed")
                        }
                        p.accepted = ack
                        confirmed = CursorFloor(event.clockId, event.roomSessionId, ack.throughSequence, ack.stateVersion)
                    }
                    pending?.let { p -> p.accepted?.let { ack ->
                        if (unsignedCompare(binding.room!!.lastSequence, ack.throughSequence) >= 0 && unsignedCompare(binding.room!!.stateVersion, ack.stateVersion) >= 0) {
                            next = next.copy(command = CommandOutcome(p.id, CommandStatus.Accepted)); pending = null
                        }
                    } }
                    if (config.clockSampling && !binding.recovering && !binding.ended) {
                        try {
                            next = next.copy(clock = clockWindow.estimate(lastEvent), clockSamples = clockWindow.freshCount(lastEvent))
                            if (next.clockSamples < 5 && clockWindow.canProbe(lastEvent)) {
                                enqueueProbe(queue, binding, lastEvent); lastProbe = lastEvent
                            }
                        } catch (error: RoomSessionFault) { throw error }
                        catch (_: Exception) { throw RoomProtocolException("Invalid clock sample") }
                    }
                    mutable.value = next
                }
                if (binding.ended) throw RoomEndedSignal()
            }
            throw RoomSessionFault(RoomFailure.Transport)
        } catch (_: RoomEndedSignal) { Unit }
        finally {
            heartbeat.cancel(); watchdog.cancel(); queue.cancel()
            withContext(NonCancellable) { mutex.withLock { outgoing = null } }
        }
    }
    private fun enqueueProbe(queue: Channel<ClientEvent>, binding: RoomReplica, now: Long) {
        val ticket = clockWindow.begin(now)
        val probe = ClientEvent.newBuilder().setClockProbe(ClockProbe.newBuilder()
            .setProbeId(ticket.id).setClientSendElapsedNanos(ticket.sentNanos)).build()
        if (!queue.trySend(binding.stamp(probe)).isSuccess) throw RoomSessionFault(RoomFailure.OutgoingFull)
    }
    private class RoomEndedSignal : Exception()
    private fun validateRecoveryFloor(snapshot: RoomState) {
        val previous = mutable.value.room
        if (previous != null && snapshot.clockId == previous.clockId && snapshot.roomSessionId == previous.roomSessionId &&
            (unsignedCompare(snapshot.lastSequence, previous.lastSequence) < 0 || unsignedCompare(snapshot.stateVersion, previous.stateVersion) < 0))
            throw RoomProtocolException("Recovery snapshot regressed")
        confirmed?.let { floor ->
            if (snapshot.clockId == floor.clock && snapshot.roomSessionId == floor.session &&
                (unsignedCompare(snapshot.lastSequence, floor.sequence) < 0 || unsignedCompare(snapshot.stateVersion, floor.version) < 0))
                throw RoomProtocolException("Recovery predates a confirmed command")
        }
    }
    private fun abandonPending() {
        pending?.let { mutable.value = mutable.value.copy(command = CommandOutcome(it.id, if (it.accepted == null) CommandStatus.Uncertain else CommandStatus.Accepted)) }
        pending = null
    }
    private fun classify(error: Exception): RoomFailure = when (error) {
        is RoomProtocolException -> RoomFailure.Protocol
        is RoomSessionFault -> error.failure
        else -> when (Status.fromThrowable(error).code) {
            Status.Code.UNAUTHENTICATED -> RoomFailure.Authentication
            Status.Code.PERMISSION_DENIED -> RoomFailure.Permission
            Status.Code.NOT_FOUND, Status.Code.FAILED_PRECONDITION -> RoomFailure.RoomUnavailable
            else -> RoomFailure.Transport
        }
    }
    private fun retryable(error: Exception) = error is RoomProtocolException || error is RoomSessionFault ||
        Status.fromThrowable(error).code in setOf(Status.Code.UNAVAILABLE, Status.Code.DEADLINE_EXCEEDED, Status.Code.RESOURCE_EXHAUSTED)
    private fun elapsedMillis(now: Long, then: Long) = ((now - then).coerceAtLeast(0)) / 1_000_000
    private companion object {
        val mutations = setOf(ClientEvent.PayloadCase.PLAY, ClientEvent.PayloadCase.QUEUE, ClientEvent.PayloadCase.PAUSE,
            ClientEvent.PayloadCase.SEEK, ClientEvent.PayloadCase.HOST_TRANSFER, ClientEvent.PayloadCase.PERMISSION_CHANGE,
            ClientEvent.PayloadCase.REMOVE_PARTICIPANT, ClientEvent.PayloadCase.END_ROOM)
        val signals = setOf(ClientEvent.PayloadCase.CLOCK_PROBE, ClientEvent.PayloadCase.READINESS, ClientEvent.PayloadCase.DRIFT)
    }
}
internal fun roomRetryDelayMillis(attempt: Int): Long {
    val cap = (100L shl (attempt - 1).coerceIn(0, 5)).coerceAtMost(2_000)
    return Random.nextLong(cap / 2, cap + 1)
}
