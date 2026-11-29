package dev.jamkit.network

import appljamkit.v1.Clock.*
import appljamkit.v1.Events.*
import appljamkit.v1.Room.*
import appljamkit.v1.Queue.*
import appljamkit.v1.Playback.*
import io.grpc.Status
import io.grpc.StatusException
import java.nio.file.Files
import java.security.KeyStore
import java.security.cert.CertificateFactory
import java.util.Properties
import java.util.concurrent.TimeUnit
import javax.net.ssl.SSLContext
import javax.net.ssl.TrustManagerFactory
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.*
import org.junit.Assert.*
import org.junit.Assume.assumeTrue
import org.junit.Test

/** Opt-in actual Go backend check; the fixture is built from this repository, not a mock. */
class GoInteropTest {
    @Test fun verifiedJwtAndElapsedStreamInteroperateWithGo() = runBlocking {
        val fixture = System.getenv("JAMKIT_GO_FIXTURE")
        assumeTrue("Set JAMKIT_GO_FIXTURE to the compiled Go fixture", !fixture.isNullOrBlank())
        val directory = Files.createTempDirectory("jamkit-kotlin-go-").toFile()
        var process: Process? = null
        var client: JamRpcClient? = null
        try {
            val running = ProcessBuilder(fixture!!, "-directory", directory.absolutePath)
                .redirectErrorStream(true).redirectOutput(directory.resolve("process.log")).start()
            process = running
            val ready = directory.resolve("ready.properties")
            withTimeout(10_000) {
                while (!ready.isFile) {
                    check(running.isAlive) { "Go fixture stopped before readiness" }
                    delay(25)
                }
            }
            val config = Properties().apply { ready.inputStream().use { load(it) } }
            val cert = directory.resolve("ca.crt").inputStream().use { CertificateFactory.getInstance("X.509").generateCertificate(it) }
            val trust = KeyStore.getInstance(KeyStore.getDefaultType()).apply { load(null); setCertificateEntry("ephemeral-go", cert) }
            val managers = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply { init(trust) }
            val tls = SSLContext.getInstance("TLS").apply { init(null, managers.trustManagers, null) }
            val channel = secureChannelBuilder(ServerEndpoint("127.0.0.1", config.getProperty("port").toInt()))
                .sslSocketFactory(tls.socketFactory).build()
            val tokens = MemoryAccessTokens().apply { replace(config.getProperty("token")) }
            val rpc = JamRpcClient(channel, tokens).also { client = it }
            val identity = rpc.getIdentity()
            assertEquals("kotlin-host", identity.participantId)
            assertTrue(identity.tokenExpiresUnixMillis > System.currentTimeMillis())
            val room = rpc.createRoom(CreateRoomRequest.newBuilder().setName("Kotlin wire check").build())
            assertTrue(room.roomId.isNotEmpty())
            assertTrue(room.inviteCode.isNotEmpty())
            val outgoing = Channel<ClientEvent>(4)
            outgoing.send(ClientEvent.newBuilder().setHello(ConnectHello.newBuilder()
                .setRoomId(room.roomId).setParticipantId("kotlin-host").setUseElapsedTime(true)).build())
            var snapshot: RoomState? = null
            var recovered = false
            val probeTime = System.nanoTime().coerceAtLeast(1)
            val reply = withTimeout(10_000) {
                rpc.connect(outgoing.receiveAsFlow()).onEach { event ->
                    if (event.hasSnapshot()) snapshot = event.snapshot
                    if (event.hasRecoveryComplete()) {
                        recovered = true
                        outgoing.send(ClientEvent.newBuilder().setClockId(event.clockId).setRoomSessionId(event.roomSessionId)
                            .setClockProbe(ClockProbe.newBuilder().setProbeId(7).setClientSendElapsedNanos(probeTime)).build())
                    }
                }.first { it.hasClockReply() }
            }
            outgoing.close()
            assertTrue(recovered)
            assertEquals("kotlin-host", snapshot?.hostId)
            assertEquals(room.roomId, snapshot?.roomId)
            assertTrue(snapshot!!.clockId.isNotEmpty())
            assertTrue(snapshot!!.roomSessionId.isNotEmpty())
            assertEquals(snapshot!!.clockId, reply.clockId)
            assertEquals(7L, reply.clockReply.probeId)
            assertEquals(probeTime, reply.clockReply.clientSendElapsedNanos)
            assertTrue(reply.clockReply.serverSendElapsedNanos >= reply.clockReply.serverReceiveElapsedNanos)
            val session = RoomSession(rpc, room.roomId, "kotlin-host")
            val sessionJob = launch { session.run() }
            try {
                val timed = withTimeout(5_000) { session.state.first { it.connection == RoomConnection.Ready && it.clockSamples >= 5 && it.clock != null } }
                assertTrue(timed.clock!!.roundTripNanos >= 0)
                assertTrue(timed.clock!!.serverTime(System.nanoTime()) >= 0)
                val submission = session.submit(ClientEvent.newBuilder().setPermissionChange(
                    PermissionChange.newBuilder().setCollaborativePlayback(true)).build())
                assertEquals(SubmissionStatus.Submitted, submission.status)
                val accepted = withTimeout(5_000) { session.state.first { it.command?.status == CommandStatus.Accepted } }
                assertEquals(submission.requestId, accepted.command!!.requestId)
                assertTrue(accepted.room!!.collaborativePlayback)
                suspend fun confirmed(event: ClientEvent): RoomSessionState {
                    val submitted = session.submit(event)
                    assertEquals(SubmissionStatus.Submitted, submitted.status)
                    return withTimeout(5_000) { session.state.first {
                        it.command?.requestId == submitted.requestId && it.command?.status == CommandStatus.Accepted
                    } }
                }
                confirmed(ClientEvent.newBuilder().setQueue(QueueMutation.newBuilder().setAction(QueueMutation.Action.ACTION_ADD)
                    .setItem(QueueItem.newBuilder().setId("kotlin-demo").setProvider("demo").setTrackId("demo:copper-lines").setDurationMillis(30_000))).build())
                val preparing = confirmed(ClientEvent.newBuilder().setPlay(PlayRequest.newBuilder().setQueueItemId("kotlin-demo")).build())
                val generation = preparing.room!!.playback.generation
                assertEquals(PlaybackStatus.PLAYBACK_STATUS_PREPARING, preparing.room!!.playback.status)
                assertTrue(session.sendSignal(ClientEvent.newBuilder().setReadiness(Readiness.newBuilder().setGeneration(generation).setReady(true)).build()))
                val running = withTimeout(5_000) { session.state.first { it.room?.playback?.status == PlaybackStatus.PLAYBACK_STATUS_PLAYING } }
                val observed = running.clock!!.serverTime(System.nanoTime())
                val timeline = running.room!!.playback
                val position = timeline.positionMillis + ((observed - timeline.referenceServerElapsedNanos).coerceAtLeast(0) / 1_000_000)
                assertTrue(session.sendSignal(ClientEvent.newBuilder().setDrift(DriftReport.newBuilder().setReportedPositionMillis(position)
                    .setPlaybackStateVersion(timeline.stateVersion).setObservedServerElapsedNanos(observed)
                    .setClockUncertaintyNanos(running.clock!!.uncertaintyAt(System.nanoTime())).setCanSeek(true)).build()))
                val feedback = withTimeout(5_000) { session.state.first { it.driftFeedback != null } }.driftFeedback!!.assessment
                assertEquals(timeline.stateVersion, feedback.playbackStateVersion)
                assertEquals(observed, feedback.observedServerElapsedNanos)
                assertEquals(0L, feedback.driftMillis)
            } finally {
                session.close()
                withContext(NonCancellable) { sessionJob.cancelAndJoin() }
            }
            tokens.replace("invalid-token")
            val error = assertThrows(StatusException::class.java) { runBlocking { rpc.getRoomState(GetRoomStateRequest.newBuilder().setRoomId(room.roomId).build()) } }
            assertEquals(Status.Code.UNAUTHENTICATED, error.status.code)
        } finally {
            client?.close()
            process?.destroy()
            process?.let { if (!it.waitFor(5, TimeUnit.SECONDS)) { it.destroyForcibly(); it.waitFor(5, TimeUnit.SECONDS) } }
            directory.deleteRecursively()
        }
    }
}
