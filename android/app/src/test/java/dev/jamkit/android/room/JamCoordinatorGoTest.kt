package dev.jamkit.android.room

import appljamkit.v1.Events.ClientEvent
import dev.jamkit.android.audio.*
import dev.jamkit.network.*
import java.nio.file.Files
import java.util.Properties
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import io.grpc.Status
import appljamkit.v1.Queue.QueueMutation
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import org.junit.Assert.*
import org.junit.Assume.assumeTrue
import org.junit.Test

/** Real Go/TLS/room model and synchronization, with software providers that produce no audio. */
class JamCoordinatorGoTest {
    private class Provider(private val scope: CoroutineScope) : AudioProvider {
        override val state = MutableStateFlow(PlaybackSnapshot())
        override val capabilities = ProviderCapabilities(true, true)
        private var start: Job? = null
        override fun search(query: String) = DemoCatalog.search(query)
        override fun resolve(id: String) = DemoCatalog.find(id)
        override suspend fun prepare(id: String) {
            start?.cancel()
            state.value = PlaybackSnapshot(track = resolve(id), status = PlaybackStatus.Preparing, durationMillis = 30_000)
            delay(10)
            state.value = state.value.copy(status = PlaybackStatus.Ready)
        }
        override fun playAt(elapsedRealtimeNanos: Long, positionMillis: Long) {
            start?.cancel()
            start = scope.launch {
                delay(((elapsedRealtimeNanos - System.nanoTime()).coerceAtLeast(0) + 999_999) / 1_000_000)
                while (isActive) {
                    val now = System.nanoTime()
                    state.value = state.value.copy(status = PlaybackStatus.Playing,
                        positionMillis = (positionMillis + (now - elapsedRealtimeNanos).coerceAtLeast(0) / 1_000_000).coerceAtMost(30_000), observedElapsedNanos = now)
                    delay(50)
                }
            }
        }
        override fun pause() { start?.cancel(); if (state.value.track != null) state.value = state.value.copy(status = PlaybackStatus.Paused) }
        override fun seek(positionMillis: Long) { state.value = state.value.copy(positionMillis = positionMillis, observedElapsedNanos = System.nanoTime(), status = if (state.value.status == PlaybackStatus.Playing) PlaybackStatus.Playing else PlaybackStatus.Paused) }
        override fun close() { start?.cancel() }
    }
    private class FaultStream(private val rpc: JamRpcClient) : RoomStream {
        val offline = AtomicBoolean()
        val loseNextConfirmation = AtomicBoolean()
        val attempts = AtomicInteger()
        val sent = CopyOnWriteArrayList<ClientEvent>()
        override fun connect(events: Flow<ClientEvent>): Flow<appljamkit.v1.Events.ServerEvent> = flow {
            attempts.incrementAndGet()
            if (offline.get()) throw Status.UNAVAILABLE.asException()
            rpc.connect(events.onEach { sent.add(it) }).collect { event ->
                if (event.hasCommandAccepted() && loseNextConfirmation.compareAndSet(true, false)) {
                    offline.set(true)
                    throw Status.UNAVAILABLE.asException()
                }
                emit(event)
            }
        }
    }
    @Test fun twoVerifiedParticipantsCreateJoinQueuePlayPauseTransferAndEnd() = runBlocking {
        val fixture = System.getenv("JAMKIT_GO_FIXTURE")
        assumeTrue("Set JAMKIT_GO_FIXTURE to the current compiled Go fixture", !fixture.isNullOrBlank())
        // Exercise the bundled provider's desktop counterpart, regardless of test order.
        val addedProvider = java.security.Security.insertProviderAt(org.conscrypt.Conscrypt.newProvider(), 1) > 0
        val directory = Files.createTempDirectory("jamkit-room-ui-go-").toFile()
        val dispatcher = Executors.newSingleThreadExecutor().asCoroutineDispatcher()
        val scope = CoroutineScope(SupervisorJob() + dispatcher)
        var process: Process? = null
        var host: JamCoordinator? = null
        var guest: JamCoordinator? = null
        try {
            val running = ProcessBuilder(fixture!!, "-directory", directory.absolutePath)
                .redirectErrorStream(true).redirectOutput(directory.resolve("process.log")).start()
            process = running
            val ready = directory.resolve("ready.properties")
            withTimeout(10_000) { while (!ready.isFile) { check(running.isAlive); delay(25) } }
            val properties = Properties().apply { ready.inputStream().use { load(it) } }
            val certificate = TrustedCertificate.parse(directory.resolve("ca.crt").readBytes())
            val port = properties.getProperty("port")
            val holders = mutableListOf<MemoryAccessTokens>()
            val players = mutableMapOf<String, RoomPlaybackController>()
            val sessions = mutableMapOf<String, RoomSession>()
            val links = mutableMapOf<String, FaultStream>()
            val connector = JamConnector { endpoint, token, selected ->
                val tokens = MemoryAccessTokens().apply { replace(token) }
                holders.add(tokens)
                val client = JamRpcClient.openWithCertificate(endpoint, tokens, selected!!)
                RpcJamConnection(client, tokens) { rpc, roomId, participant, provider ->
                    val transport = FaultStream(rpc).also { links[participant] = it }
                    val session = RoomSession(transport, roomId, participant, config = RoomSessionConfig(maxReconnects = 0))
                    val player = RoomPlaybackController(session, provider, System::nanoTime)
                    players[participant] = player; sessions[participant] = session
                    object : JamBinding {
                        override val roomState = session.state
                        override val audioState = player.state
                        override suspend fun run() = coroutineScope {
                            val audio = launch { player.run() }
                            try { withContext(Dispatchers.Default) { session.run() } }
                            finally { player.close(); withContext(NonCancellable) { audio.cancelAndJoin() } }
                        }
                        override suspend fun submit(command: ClientEvent) = session.submit(command)
                        override suspend fun acknowledgeUncertain(requestId: String) = session.acknowledgeUncertain(requestId)
                        override suspend fun setForeground(active: Boolean) = player.setForeground(active)
                        override suspend fun resume() = player.resume()
                        override suspend fun retryConnection() = session.retryConnection()
                        override fun close() { player.close(); session.close() }
                    }
                }
            }
            val hostPlayer = Provider(scope); val guestPlayer = Provider(scope)
            val hostModel = JamCoordinator(scope, connector, hostPlayer) { hostPlayer.pause() }.also { host = it }
            val guestModel = JamCoordinator(scope, connector, guestPlayer) { guestPlayer.pause() }.also { guest = it }
            var checkpoint = 0
            suspend fun wait(model: JamCoordinator, predicate: (JamState) -> Boolean): JamState {
                val current = ++checkpoint
                return try { withTimeout(10_000) { model.state.first(predicate) } }
                catch (timeout: TimeoutCancellationException) {
                    val state = model.state.value
                    throw AssertionError("Checkpoint $current: phase=${state.phase}, problem=${state.problem}, connection=${state.room?.connection}, command=${state.room?.command}, samples=${state.room?.clockSamples}, audio=${state.audio.phase}", timeout)
                }
            }
            suspend fun action(model: JamCoordinator, command: () -> Unit): JamState {
                val previous = model.state.value.room?.command?.requestId
                withContext(dispatcher) { command() }
                return wait(model) { it.room?.command?.status == CommandStatus.Accepted && it.room?.command?.requestId != previous }
            }
            withContext(dispatcher) {
                hostModel.connect("127.0.0.1", port, properties.getProperty("token"), certificate)
                guestModel.connect("127.0.0.1", port, properties.getProperty("guest_token"), certificate)
            }
            wait(hostModel) { it.phase == JamPhase.Ready }; wait(guestModel) { it.phase == JamPhase.Ready }
            assertEquals("kotlin-host", hostModel.state.value.participantId)
            assertEquals("kotlin-guest", guestModel.state.value.participantId)
            withContext(dispatcher) { hostModel.create("Original demo session", false) }
            val created = wait(hostModel) { it.room?.connection == RoomConnection.Ready }
            val invitation = InviteLink.forServer(created.server, created.inviteCode)!!
            withContext(dispatcher) { guestModel.invitations.receive(invitation.encode()) }
            assertEquals(JamPhase.Ready, guestModel.state.value.phase)
            withContext(dispatcher) { guestModel.joinPendingInvitation() }
            wait(guestModel) { it.room?.connection == RoomConnection.Ready }
            assertNull(guestModel.invitations.state.value)
            wait(hostModel) { it.room?.room?.participantIdsCount == 2 && ((it.room?.clockSamples ?: 0) >= 5) }
            wait(guestModel) { it.room?.clockSamples?.let { count -> count >= 5 } == true }
            assertEquals("Original demo session", guestModel.state.value.room!!.room!!.name)
            action(hostModel) { hostModel.addTrack(DemoCatalog.tracks[0].id) }
            wait(guestModel) { it.room?.room?.queue?.itemsCount == 1 }
            val item = hostModel.state.value.room!!.room!!.queue.getItems(0).id
            withContext(dispatcher) { guestModel.playQueue(item) }
            assertFalse(guestModel.state.value.canControl)
            action(hostModel) { hostModel.playQueue(item) }
            wait(hostModel) { it.audio.phase == SyncPlaybackPhase.Playing }
            wait(guestModel) { it.audio.phase == SyncPlaybackPhase.Playing }
            assertEquals(DemoCatalog.tracks[0].id, hostPlayer.state.value.track!!.id)
            assertEquals(DemoCatalog.tracks[0].id, guestPlayer.state.value.track!!.id)
            val oldClockRevision = sessions.getValue("kotlin-host").state.value.clockRevision
            val playCommand = hostModel.state.value.room!!.command!!.requestId
            withContext(dispatcher) { players.getValue("kotlin-host").networkChanged() }
            wait(hostModel) { (it.room?.clockRevision ?: 0) > oldClockRevision && (it.room?.clockSamples ?: 0) >= 5 && it.audio.phase == SyncPlaybackPhase.Playing }
            assertEquals(playCommand, hostModel.state.value.room!!.command!!.requestId)
            assertEquals(1, hostModel.state.value.room!!.room!!.queue.itemsCount)
            assertEquals(SyncPlaybackPhase.Playing, guestModel.state.value.audio.phase)
            val guestLink = links.getValue("kotlin-guest")
            guestLink.loseNextConfirmation.set(true)
            withContext(dispatcher) { guestModel.vote(item) }
            val paused = wait(guestModel) { it.room?.connection == RoomConnection.WaitingForRetry && it.room?.command?.status == CommandStatus.Uncertain }
            val uncertainId = paused.room!!.command!!.requestId
            wait(hostModel) { it.room?.room?.queue?.getItems(0)?.votes == 1 }
            delay(200); assertEquals(1, guestLink.attempts.get())
            withContext(dispatcher) { guestModel.reconnectRoom() }
            wait(guestModel) { it.room?.connection == RoomConnection.WaitingForRetry && it.room?.retryRounds == 1L }
            assertEquals(2, guestLink.attempts.get())
            guestLink.offline.set(false)
            withContext(dispatcher) { guestModel.reconnectRoom() }
            wait(guestModel) { it.room?.connection == RoomConnection.Ready && (it.room?.clockSamples ?: 0) >= 5 && it.audio.phase == SyncPlaybackPhase.Playing }
            assertEquals(2L, guestModel.state.value.room!!.retryRounds)
            assertEquals(uncertainId, guestModel.state.value.room!!.command!!.requestId)
            assertEquals(CommandStatus.Uncertain, guestModel.state.value.room!!.command!!.status)
            assertFalse(guestModel.state.value.canMutate)
            assertEquals(1, guestModel.state.value.room!!.room!!.queue.getItems(0).votes)
            assertEquals(1, guestLink.sent.count { it.hasQueue() && it.queue.action == QueueMutation.Action.ACTION_VOTE })
            assertTrue(guestLink.sent.none { it.hasPlay() || it.hasPause() || it.hasSeek() })
            withContext(dispatcher) { guestModel.acknowledgeUncertain() }
            wait(guestModel) { it.canMutate }
            action(hostModel) { hostModel.toggle() }
            wait(hostModel) { it.audio.phase == SyncPlaybackPhase.Paused }
            wait(guestModel) { it.audio.phase == SyncPlaybackPhase.Paused }
            assertNotEquals(PlaybackStatus.Playing, hostPlayer.state.value.status)
            action(hostModel) { hostModel.transfer("kotlin-guest") }
            wait(guestModel) { it.host }
            assertFalse(hostModel.state.value.host)
            withContext(dispatcher) { guestModel.endRoom() }
            wait(hostModel) { it.room?.connection == RoomConnection.Ended }
            wait(guestModel) { it.room?.connection == RoomConnection.Ended }
            withContext(dispatcher) { hostModel.leave(true); guestModel.leave(true) }
            wait(hostModel) { it.phase == JamPhase.Offline }; wait(guestModel) { it.phase == JamPhase.Offline }
            assertTrue(holders.all { it.currentToken() == null })
        } finally {
            withContext(NonCancellable + dispatcher) { host?.close(); guest?.close(); scope.cancel() }
            dispatcher.close()
            process?.destroy()
            process?.let { if (!it.waitFor(5, TimeUnit.SECONDS)) { it.destroyForcibly(); it.waitFor(5, TimeUnit.SECONDS) } }
            directory.deleteRecursively()
            if (addedProvider) java.security.Security.removeProvider("Conscrypt")
        }
    }
}
