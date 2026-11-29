package dev.jamkit.network

import appljamkit.v1.Events.*
import appljamkit.v1.Room.*
import appljamkit.v1.JamServiceGrpcKt.JamServiceCoroutineImplBase
import io.grpc.*
import io.grpc.netty.shaded.io.grpc.netty.GrpcSslContexts
import io.grpc.netty.shaded.io.grpc.netty.NettyServerBuilder
import io.grpc.netty.shaded.io.netty.handler.ssl.util.SelfSignedCertificate
import io.grpc.okhttp.OkHttpChannelBuilder
import java.security.KeyStore
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import javax.net.ssl.SSLContext
import javax.net.ssl.TrustManagerFactory
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.*
import org.junit.Assert.*
import org.junit.Test

class JamRpcClientTest {
    @Test fun endpointRejectsResolverUrisPathsAndInvalidPorts() {
        listOf("", " localhost", "dns:///example.com", "https://example.com", "host/path", "host:443", "a..b", "a".repeat(64)+".com").forEach {
            assertThrows(IllegalArgumentException::class.java) { ServerEndpoint(it) }
        }
        assertThrows(IllegalArgumentException::class.java) { ServerEndpoint("localhost", 0) }
        assertThrows(IllegalArgumentException::class.java) { ServerEndpoint("localhost", 65536) }
        assertEquals("example.com:443", ServerEndpoint("EXAMPLE.COM").toString())
        assertEquals("::1", ServerEndpoint("::1").host)
        assertThrows(IllegalArgumentException::class.java) { ServerEndpoint("[::1]") }
        assertThrows(IllegalArgumentException::class.java) { ServerEndpoint("a:b:c") }
    }
    @Test fun tlsUnaryCallsUseFreshTokensAndHaveDeadlines() = runBlocking {
        Fixture().use { f ->
            f.tokens.replace("first")
            assertEquals("room-1", f.client.createRoom(create).roomId)
            f.tokens.replace("second")
            assertEquals("room-1", f.client.createRoom(create).roomId)
            assertEquals(listOf("Bearer first", "Bearer second"), f.authorizations)
            assertEquals(2, f.deadlines.size)
            assertTrue(f.deadlines.all { it in 1..10_000 })
            f.tokens.clear()
            val error = assertThrows(StatusException::class.java) { runBlocking { f.client.createRoom(create) } }
            assertEquals(Status.Code.UNAUTHENTICATED, error.status.code)
            assertEquals(2, f.service.calls.get())
        }
    }
    @Test fun untrustedCertificateFailsBeforeCredentialsReachServer() = runBlocking {
        Fixture().use { f ->
            f.tokens.replace("secret")
            JamRpcClient.open(ServerEndpoint("localhost", f.server.port), f.tokens).use { client ->
                val error = assertThrows(StatusException::class.java) { runBlocking { client.createRoom(create) } }
                assertEquals(Status.Code.UNAVAILABLE, error.status.code)
            }
            assertTrue(f.authorizations.isEmpty())
            assertEquals(0, f.service.calls.get())
        }
    }
    @Test fun rejectsTls12OnlyServerBeforeSendingCredentials() = runBlocking {
        Fixture(arrayOf("TLSv1.2")).use { f ->
            f.tokens.replace("secret")
            val error = assertThrows(StatusException::class.java) { runBlocking { f.client.createRoom(create) } }
            assertEquals(Status.Code.UNAVAILABLE, error.status.code)
            assertTrue(error.cause is javax.net.ssl.SSLHandshakeException)
            assertTrue(f.authorizations.isEmpty())
        }
    }
    @Test fun selectedCertificatePreservesTrustAndHostnameVerification() = runBlocking {
        Fixture().use { f ->
            f.tokens.replace("token")
            val certificate = f.trustedCertificate()
            assertTrue(certificate.sha256.matches(Regex("[0-9A-F]{2}(:[0-9A-F]{2}){31}")))
            JamRpcClient.openWithCertificate(ServerEndpoint("localhost", f.server.port), f.tokens, certificate).use {
                assertEquals("room-1", it.createRoom(create).roomId)
            }
            JamRpcClient.openWithCertificate(ServerEndpoint("127.0.0.1", f.server.port), f.tokens, certificate).use {
                val error = assertThrows(StatusException::class.java) { runBlocking { it.createRoom(create) } }
                assertEquals(Status.Code.UNAVAILABLE, error.status.code)
                assertTrue(error.cause is javax.net.ssl.SSLPeerUnverifiedException)
            }
        }
    }
    @Test fun invalidOrOversizedCertificateCannotBeInstalled() {
        listOf(byteArrayOf(), "invalid".toByteArray(), ByteArray(TrustedCertificate.MAX_BYTES + 1)).forEach {
            assertThrows(Exception::class.java) { TrustedCertificate.parse(it) }
        }
    }
    @Test fun hostnameVerificationRejectsWrongServerName() = runBlocking {
        Fixture().use { f ->
            f.tokens.replace("secret")
            val channel = f.builder("127.0.0.1").build()
            JamRpcClient(channel, f.tokens).use { client ->
                val error = assertThrows(StatusException::class.java) { runBlocking { client.createRoom(create) } }
                assertEquals(Status.Code.UNAVAILABLE, error.status.code)
                assertTrue(error.cause is javax.net.ssl.SSLPeerUnverifiedException)
            }
            assertTrue(f.authorizations.isEmpty())
        }
    }
    @Test fun streamCarriesTypedMessagesAndCancellationReleasesServer() = runBlocking {
        Fixture().use { f ->
            f.tokens.replace("stream-token")
            val outgoing = Channel<ClientEvent>(4)
            val response = CompletableDeferred<ServerEvent>()
            val collector = launch {
                f.client.connect(outgoing.receiveAsFlow()).collect { response.complete(it) }
            }
            outgoing.send(ClientEvent.newBuilder().setHello(ConnectHello.newBuilder().setRoomId("room-1").setUseElapsedTime(true)).build())
            val event = withTimeout(5000) { response.await() }
            assertEquals("clock-1", event.clockId)
            assertEquals("session-1", event.roomSessionId)
            assertTrue(event.hasRecoveryComplete())
            assertEquals("room-1", f.service.hello.await().hello.roomId)
            collector.cancelAndJoin()
            withTimeout(5000) { f.service.streamClosed.await() }
            outgoing.close()
            assertEquals(listOf("Bearer stream-token"), f.authorizations)
        }
    }
    @Test fun oversizedInboundMessageIsRejected() = runBlocking {
        Fixture().use { f ->
            f.tokens.replace("token")
            val error = assertThrows(StatusException::class.java) {
                runBlocking { f.client.getRoomState(GetRoomStateRequest.getDefaultInstance()) }
            }
            assertEquals(Status.Code.RESOURCE_EXHAUSTED, error.status.code)
        }
    }
    @Test fun closingTheClientCancelsItsOpenStream() = runBlocking {
        Fixture().use { f ->
            f.tokens.replace("token")
            val outgoing = Channel<ClientEvent>(1)
            outgoing.send(ClientEvent.newBuilder().setHello(ConnectHello.getDefaultInstance()).build())
            val received = CompletableDeferred<Unit>()
            val stopped = CompletableDeferred<Status.Code>()
            val collector = launch {
                try { f.client.connect(outgoing.receiveAsFlow()).collect { received.complete(Unit) } }
                catch (error: StatusException) { stopped.complete(error.status.code) }
            }
            withTimeout(5000) { received.await() }
            f.client.close()
            withTimeout(5000) { stopped.await(); f.service.streamClosed.await(); collector.join() }
            outgoing.close()
            Unit
        }
    }
    @Test fun unavailableMutationIsNotAutomaticallyRetried() = runBlocking {
        Fixture().use { f ->
            f.tokens.replace("token")
            f.service.fail = true
            val error = assertThrows(StatusException::class.java) { runBlocking { f.client.createRoom(create) } }
            assertEquals(Status.Code.UNAVAILABLE, error.status.code)
            assertEquals(1, f.service.calls.get())
        }
    }

    private class Service : JamServiceCoroutineImplBase() {
        val calls = AtomicInteger()
        var fail = false
        val hello = CompletableDeferred<ClientEvent>()
        val streamClosed = CompletableDeferred<Unit>()
        override suspend fun createRoom(request: CreateRoomRequest): CreateRoomResponse {
            calls.incrementAndGet()
            if (fail) throw Status.UNAVAILABLE.asException()
            return CreateRoomResponse.newBuilder().setRoomId("room-1").setInviteCode("invite").build()
        }
        override suspend fun getRoomState(request: GetRoomStateRequest): RoomState =
            RoomState.newBuilder().setRoomId("x".repeat(2 * 1024 * 1024)).build()
        override fun connect(requests: Flow<ClientEvent>): Flow<ServerEvent> = flow {
            try {
                requests.collect {
                    hello.complete(it)
                    emit(ServerEvent.newBuilder().setClockId("clock-1").setRoomSessionId("session-1")
                        .setRecoveryComplete(RecoveryComplete.getDefaultInstance()).build())
                }
            } finally { streamClosed.complete(Unit) }
        }
    }
    private class Fixture(protocols: Array<String> = arrayOf("TLSv1.3")) : AutoCloseable {
        private val certificate = SelfSignedCertificate("localhost")
        val service = Service()
        val authorizations = java.util.Collections.synchronizedList(mutableListOf<String>())
        val deadlines = java.util.Collections.synchronizedList(mutableListOf<Long>())
        val server: Server
        val tokens = MemoryAccessTokens()
        private val tls: SSLContext
        val client: JamRpcClient
        init {
            val interceptor = object : ServerInterceptor {
                override fun <ReqT : Any?, RespT : Any?> interceptCall(call: ServerCall<ReqT, RespT>, headers: Metadata, next: ServerCallHandler<ReqT, RespT>): ServerCall.Listener<ReqT> {
                    headers.get(Metadata.Key.of("authorization", Metadata.ASCII_STRING_MARSHALLER))?.let { authorizations.add(it) }
                    Context.current().deadline?.let { deadlines.add(it.timeRemaining(TimeUnit.MILLISECONDS)) }
                    return next.startCall(call, headers)
                }
            }
            server = NettyServerBuilder.forPort(0)
                .sslContext(GrpcSslContexts.forServer(certificate.certificate(), certificate.privateKey()).protocols(*protocols).build())
                .addService(ServerInterceptors.intercept(service, interceptor)).build().start()
            val store = KeyStore.getInstance(KeyStore.getDefaultType()).apply { load(null); setCertificateEntry("test", certificate.cert()) }
            val trust = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply { init(store) }
            tls = SSLContext.getInstance("TLS").apply { init(null, trust.trustManagers, null) }
            client = JamRpcClient(builder("localhost").build(), tokens)
        }
        fun trustedCertificate() = TrustedCertificate.parse(certificate.certificate().readBytes())
        fun builder(host: String): OkHttpChannelBuilder = secureChannelBuilder(ServerEndpoint(host, server.port))
            .sslSocketFactory(tls.socketFactory)
        override fun close() {
            client.close()
            server.shutdownNow().awaitTermination(5, TimeUnit.SECONDS)
            certificate.delete()
        }
    }
    private companion object { val create = CreateRoomRequest.newBuilder().setName("Native test").build() }
}
