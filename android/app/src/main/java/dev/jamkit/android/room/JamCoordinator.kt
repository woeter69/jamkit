package dev.jamkit.android.room

import appljamkit.v1.Events.*
import appljamkit.v1.Playback.*
import appljamkit.v1.Playback.PlaybackStatus as RemotePlaybackStatus
import appljamkit.v1.Queue.*
import dev.jamkit.android.audio.*
import dev.jamkit.android.invite.InvitationInbox
import dev.jamkit.network.*
import io.grpc.Status
import java.util.UUID
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*

enum class JamPhase { Offline, Connecting, Ready, Creating, Joining, InRoom, Leaving }
enum class JamProblem { IncompatibleServer, UnsupportedTls, Endpoint, Credentials, Certificate, Connection, Authentication, Forbidden, Invite, Busy, Changed, Unsupported, UncertainCreation, Unexpected }
data class JamState(
    val phase: JamPhase = JamPhase.Offline,
    val server: String = "",
    val participantId: String = "",
    val tokenExpiresUnixMillis: Long = 0,
    val roomId: String = "",
    val inviteCode: String = "",
    val inviteExpiresUnixNanos: Long = 0,
    val room: RoomSessionState? = null,
    val audio: SyncPlaybackState = SyncPlaybackState(),
    val problem: JamProblem? = null,
) {
    val ownsPlayer: Boolean get() = phase in setOf(JamPhase.Creating, JamPhase.Joining, JamPhase.InRoom, JamPhase.Leaving)
    val canMutate: Boolean get() = phase == JamPhase.InRoom && room?.connection == RoomConnection.Ready &&
        room.command?.status !in setOf(CommandStatus.Pending, CommandStatus.Uncertain)
    val host: Boolean get() = participantId.isNotEmpty() && room?.room?.hostId == participantId
    val canControl: Boolean get() = canMutate && (host || room?.room?.collaborativePlayback == true)
}

interface JamActions {
    fun connect(host: String, port: String, token: String, certificate: TrustedCertificate?)
    fun create(name: String, collaborative: Boolean)
    fun join(code: String)
    fun leave(disconnect: Boolean = false)
    fun clearProblem()
    fun acknowledgeUncertain()
    fun resumeLocal()
    fun reconnectRoom()
    fun addTrack(id: String)
    fun playQueue(id: String, automatic: Boolean = false)
    fun removeQueue(id: String)
    fun vote(id: String)
    fun move(id: String, position: Int)
    fun collaborative(enabled: Boolean)
    fun transfer(id: String)
    fun removeParticipant(id: String)
    fun endRoom()
}

/** Owner-dispatcher coordinator. UI state contains verified metadata only, never credentials. */
class JamCoordinator(
    private val scope: CoroutineScope,
    private val connector: JamConnector,
    private val provider: AudioProvider,
    private val takePlayer: suspend () -> Unit,
) : AutoCloseable, JamActions {
    private val mutable = MutableStateFlow(JamState())
    val state = mutable.asStateFlow()
    val invitations = InvitationInbox()
    private var connection: JamConnection? = null
    private var binding: JamBinding? = null
    private var bindingJob: Job? = null
    private var operation: Job? = null
    private var commandJob: Job? = null
    private var revision = 0L
    private var closed = false
    private var foreground = true

    override fun connect(host: String, port: String, token: String, certificate: TrustedCertificate?) {
        if (closed || operation?.isActive == true || binding != null) return
        val endpoint = try { ServerEndpoint(host, port.toInt()) } catch (_: Exception) { problem(JamProblem.Endpoint); return }
        if (token.isBlank() || token.length > 4096) { problem(JamProblem.Credentials); return }
        val expected = ++revision
        mutable.value = JamState(phase = JamPhase.Connecting, server = endpoint.toString())
        operation = scope.launch {
            var candidate: JamConnection? = null
            try {
                connection?.close(); connection = null
                candidate = connector.open(endpoint, token, certificate)
                val identity = candidate.identity()
                ensureActive()
                check(identity.participantId.isNotEmpty() && identity.participantId.toByteArray().size <= 128) { "Invalid verified identity" }
                if (expected != revision || closed) return@launch
                connection = candidate; candidate = null
                mutable.value = JamState(phase = JamPhase.Ready, server = endpoint.toString(), participantId = identity.participantId,
                    tokenExpiresUnixMillis = identity.tokenExpiresUnixMillis)
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) { if (expected == revision && !closed) mutable.value = JamState(problem = classify(error)) }
            finally { candidate?.close() }
        }
    }
    override fun create(name: String, collaborative: Boolean) {
        if (name.trim().toByteArray().size !in 1..160) { problem(JamProblem.Changed); return }
        enter(JamPhase.Creating) { client ->
            val created = client.create(name.trim(), collaborative)
            check(created.roomId.isNotEmpty() && created.inviteCode.isNotEmpty())
            mutable.value = mutable.value.copy(inviteCode = created.inviteCode, inviteExpiresUnixNanos = created.inviteExpiresUnixNanos)
            created.roomId
        }
    }
    override fun join(code: String) = joinRoom(code) {}
    fun joinPendingInvitation() {
        val incoming = invitations.state.value ?: return
        val link = incoming.link ?: return
        if (state.value.server != link.endpoint.toString() || state.value.phase != JamPhase.Ready) return
        joinRoom(link.code) { invitations.dismiss(incoming.id) }
    }
    private fun joinRoom(code: String, onEntered: () -> Unit) {
        if (code.trim().length !in 1..128) { problem(JamProblem.Invite); return }
        enter(JamPhase.Joining, onEntered) { client ->
            val joined = client.join(code.trim())
            check(joined.participantId == mutable.value.participantId && joined.roomId.isNotEmpty())
            joined.roomId
        }
    }
    private fun enter(phase: JamPhase, onEntered: () -> Unit = {}, action: suspend (JamConnection) -> String) {
        val client = connection ?: return
        if (closed || mutable.value.phase != JamPhase.Ready || operation?.isActive == true) return
        val expected = revision
        mutable.value = mutable.value.copy(phase = phase, problem = null, inviteCode = "", inviteExpiresUnixNanos = 0)
        operation = scope.launch {
            try {
                takePlayer()
                ensureActive()
                val roomId = action(client)
                ensureActive()
                check(roomId.toByteArray().size <= 128)
                if (expected != revision || closed) return@launch
                attach(client.bind(roomId, mutable.value.participantId, provider), roomId)
                onEntered()
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) {
                if (expected == revision && !closed) {
                    val failure = if (phase == JamPhase.Creating && Status.fromThrowable(error).code in setOf(Status.Code.UNAVAILABLE, Status.Code.DEADLINE_EXCEEDED)) JamProblem.UncertainCreation else classify(error)
                    if (failure == JamProblem.Authentication) { connection?.close(); connection = null; mutable.value = JamState(problem = failure) }
                    else mutable.value = mutable.value.copy(phase = JamPhase.Ready, problem = failure)
                }
            }
        }
    }
    private fun attach(next: JamBinding, roomId: String) {
        binding = next
        mutable.value = mutable.value.copy(phase = JamPhase.InRoom, roomId = roomId, room = next.roomState.value, audio = next.audioState.value)
        bindingJob = scope.launch {
            coroutineScope {
                val rooms = launch { next.roomState.collect { room ->
                    if (binding === next && !closed) mutable.value = mutable.value.copy(room = room,
                        problem = when (room.failure) { RoomFailure.Authentication -> JamProblem.Authentication; RoomFailure.Permission -> JamProblem.Forbidden; else -> mutable.value.problem })
                } }
                val audio = launch { next.audioState.collect { if (binding === next && !closed) mutable.value = mutable.value.copy(audio = it) } }
                try { next.setForeground(foreground); next.run() }
                catch (cancelled: CancellationException) { throw cancelled }
                catch (_: Exception) { if (binding === next && !closed) problem(JamProblem.Connection) }
                finally { rooms.cancel(); audio.cancel(); next.close() }
            }
        }
    }
    override fun leave(disconnect: Boolean) {
        if (closed) return
        val mustDisconnect = disconnect || mutable.value.problem == JamProblem.Authentication || mutable.value.room?.failure == RoomFailure.Authentication
        val expected = ++revision
        val previousOperation = operation; previousOperation?.cancel()
        commandJob?.cancel()
        val previous = binding; val previousJob = bindingJob
        previous?.close(); previousJob?.cancel()
        binding = null; bindingJob = null
        mutable.value = mutable.value.copy(phase = JamPhase.Leaving, problem = null)
        operation = scope.launch {
            withContext(NonCancellable) {
                previousOperation?.join(); previousJob?.join()
                provider.pause()
            }
            if (expected != revision || closed) return@launch
            if (mustDisconnect) { connection?.close(); connection = null }
            if (!closed) mutable.value = if (connection == null) JamState() else mutable.value.copy(phase = JamPhase.Ready,
                roomId = "", inviteCode = "", inviteExpiresUnixNanos = 0, room = null, audio = SyncPlaybackState())
        }
    }
    fun setForeground(active: Boolean) {
        foreground = active
        val current = binding ?: return
        scope.launch { if (binding === current) current.setForeground(active) }
    }
    override fun reconnectRoom() {
        val current = binding ?: return
        if (state.value.room?.connection != RoomConnection.WaitingForRetry) return
        scope.launch { if (binding === current && !closed) current.retryConnection() }
    }
    override fun resumeLocal() { val current = binding ?: return; scope.launch { if (binding === current) current.resume() } }
    override fun acknowledgeUncertain() {
        val current = binding ?: return
        val id = state.value.room?.command?.takeIf { it.status == CommandStatus.Uncertain }?.requestId ?: return
        scope.launch { if (binding === current) current.acknowledgeUncertain(id) }
    }
    override fun clearProblem() { mutable.value = mutable.value.copy(problem = null) }

    override fun addTrack(id: String) {
        if (!state.value.canMutate) return
        val track = try { DemoCatalog.find(id) } catch (_: Exception) { problem(JamProblem.Unsupported); return }
        command(ClientEvent.newBuilder().setQueue(QueueMutation.newBuilder().setAction(QueueMutation.Action.ACTION_ADD)
            .setItem(QueueItem.newBuilder().setId(UUID.randomUUID().toString()).setProvider("demo").setTrackId(track.id).setDurationMillis(track.durationMillis))).build())
    }
    override fun playQueue(id: String, automatic: Boolean) {
        val item = state.value.room?.room?.queue?.itemsList?.firstOrNull { it.id == id } ?: return
        if (!state.value.canControl) return
        val local = DemoCatalog.tracks.firstOrNull { it.id == item.trackId }
        if (item.provider != "demo" || local == null || (item.durationMillis > 0 && item.durationMillis != local.durationMillis)) { problem(JamProblem.Unsupported); return }
        command(ClientEvent.newBuilder().setPlay(PlayRequest.newBuilder().setQueueItemId(id).setAutoAdvance(automatic)).build())
    }
    fun toggle() {
        if (!state.value.canControl) return
        val playback = state.value.room?.room?.playback ?: return
        if (playback.status in setOf(RemotePlaybackStatus.PLAYBACK_STATUS_PREPARING, RemotePlaybackStatus.PLAYBACK_STATUS_SCHEDULED, RemotePlaybackStatus.PLAYBACK_STATUS_PLAYING))
            command(ClientEvent.newBuilder().setPause(PauseRequest.getDefaultInstance()).build())
        else if (playback.trackId.isNotEmpty()) command(ClientEvent.newBuilder().setPlay(PlayRequest.getDefaultInstance()).build())
        else state.value.room?.room?.queue?.itemsList?.firstOrNull()?.let { playQueue(it.id) }
    }
    fun seek(position: Long) { if (state.value.canControl) command(ClientEvent.newBuilder().setSeek(SeekRequest.newBuilder().setPositionMillis(position.coerceIn(0, 86_400_000))).build()) }
    fun skip(delta: Int) {
        if (!state.value.canControl) return
        val room = state.value.room?.room ?: return
        val index = room.queue.itemsList.indexOfFirst { it.id == room.playback.queueItemId }
        val next = if (index < 0 && delta > 0) 0 else index + delta
        room.queue.itemsList.getOrNull(next)?.let { playQueue(it.id, room.playback.autoAdvance) }
    }
    override fun removeQueue(id: String) {
        val item = state.value.room?.room?.queue?.itemsList?.firstOrNull { it.id == id } ?: return
        if (state.value.canMutate && (state.value.host || item.addedBy == state.value.participantId))
            command(ClientEvent.newBuilder().setQueue(QueueMutation.newBuilder().setAction(QueueMutation.Action.ACTION_REMOVE).setItemId(id)).build())
    }
    override fun vote(id: String) { if (state.value.canMutate) command(ClientEvent.newBuilder().setQueue(QueueMutation.newBuilder().setAction(QueueMutation.Action.ACTION_VOTE).setItemId(id)).build()) }
    override fun move(id: String, position: Int) { if (state.value.canControl) command(ClientEvent.newBuilder().setQueue(QueueMutation.newBuilder().setAction(QueueMutation.Action.ACTION_MOVE).setItemId(id).setPosition(position)).build()) }
    override fun collaborative(enabled: Boolean) { if (state.value.canMutate && state.value.host) command(ClientEvent.newBuilder().setPermissionChange(PermissionChange.newBuilder().setCollaborativePlayback(enabled)).build()) }
    override fun transfer(id: String) { if (state.value.canMutate && state.value.host) command(ClientEvent.newBuilder().setHostTransfer(HostTransfer.newBuilder().setNewHostId(id)).build()) }
    override fun removeParticipant(id: String) { if (state.value.canMutate && state.value.host) command(ClientEvent.newBuilder().setRemoveParticipant(RemoveParticipant.newBuilder().setParticipantId(id)).build()) }
    override fun endRoom() { if (state.value.canMutate && state.value.host) command(ClientEvent.newBuilder().setEndRoom(EndRoom.getDefaultInstance()).build()) }
    private fun command(event: ClientEvent) {
        val current = binding ?: return
        if (closed || commandJob?.isActive == true) return
        commandJob = scope.launch {
            val result = current.submit(event)
            if (binding !== current || closed) return@launch
            mutable.value = mutable.value.copy(room = current.roomState.value, problem = when (result.status) {
                SubmissionStatus.Submitted -> null
                SubmissionStatus.Busy -> JamProblem.Busy
                SubmissionStatus.Uncertain -> JamProblem.Changed
                else -> JamProblem.Connection
            })
        }
    }
    override fun close() {
        closed = true; ++revision
        operation?.cancel(); commandJob?.cancel()
        binding?.close(); bindingJob?.cancel(); binding = null
        connection?.close(); connection = null
    }
    private fun problem(problem: JamProblem) { if (!closed) mutable.value = mutable.value.copy(problem = problem) }
    private fun classify(error: Exception): JamProblem {
        if (generateSequence(error as Throwable?) { it.cause }.take(12).any { it is javax.net.ssl.SSLException }) return JamProblem.Certificate
        if (error is TlsUnavailableException) return JamProblem.UnsupportedTls
        return when (Status.fromThrowable(error).code) {
        Status.Code.UNIMPLEMENTED -> JamProblem.IncompatibleServer
        Status.Code.UNAUTHENTICATED -> JamProblem.Authentication
        Status.Code.PERMISSION_DENIED -> JamProblem.Forbidden
        Status.Code.NOT_FOUND -> JamProblem.Invite
        Status.Code.UNAVAILABLE, Status.Code.DEADLINE_EXCEEDED -> JamProblem.Connection
        Status.Code.RESOURCE_EXHAUSTED -> JamProblem.Busy
        Status.Code.INVALID_ARGUMENT, Status.Code.FAILED_PRECONDITION -> JamProblem.Changed
        else -> if (error is IllegalArgumentException) JamProblem.Credentials else JamProblem.Unexpected
        }
    }
}
