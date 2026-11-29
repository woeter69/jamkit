package dev.jamkit.network

import appljamkit.v1.Events.*
import appljamkit.v1.Room.*
import appljamkit.v1.Library.*
import appljamkit.v1.JamServiceGrpcKt.JamServiceCoroutineStub
import appljamkit.v1.LibraryServiceGrpcKt.LibraryServiceCoroutineStub
import io.grpc.ManagedChannel
import io.grpc.okhttp.OkHttpChannelBuilder
import java.net.IDN
import java.net.URI
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.flow.Flow

/** A host and port, never an arbitrary gRPC resolver URI or authority override. */
class ServerEndpoint(host: String, val port: Int = 443) {
    val host: String
    init {
        require(port in 1..65535) { "Invalid server port" }
        require(host.isNotEmpty() && host == host.trim() && host.length <= 253) { "Invalid server host" }
        val ascii = if (':' in host) {
            require('[' !in host && ']' !in host && '%' !in host) { "Invalid IPv6 host" }
            val uri = try { URI("https://[$host]") } catch (_: java.net.URISyntaxException) {
                throw IllegalArgumentException("Invalid IPv6 host")
            }
            require(uri.host == "[$host]") { "Invalid IPv6 host" }
            host.lowercase(java.util.Locale.ROOT)
        } else IDN.toASCII(host, IDN.USE_STD3_ASCII_RULES).lowercase(java.util.Locale.ROOT)
        require(ascii.length <= 253) { "Invalid server host" }
        require(':' in ascii || ascii.split('.').all { it.isNotEmpty() && it.length <= 63 }) { "Invalid server host" }
        this.host = ascii
    }
    override fun toString() = if (':' in host) "[$host]:$port" else "$host:$port"
}

/** Owns one TLS channel. Calls are never automatically retried; mutations can be ambiguous. */
class JamRpcClient internal constructor(private val channel: ManagedChannel, tokens: AccessTokenSource) : AutoCloseable, RoomStream {
    private val credentials = BearerCredentials(tokens)
    private val jam = JamServiceCoroutineStub(channel).withCallCredentials(credentials)
    private val library = LibraryServiceCoroutineStub(channel).withCallCredentials(credentials)
    private fun jamCall() = jam.withDeadlineAfter(10, TimeUnit.SECONDS)
    private fun libraryCall() = library.withDeadlineAfter(10, TimeUnit.SECONDS)

    suspend fun getIdentity() = jamCall().getIdentity(GetIdentityRequest.getDefaultInstance())
    suspend fun createRoom(request: CreateRoomRequest) = jamCall().createRoom(request)
    suspend fun joinRoom(request: JoinRoomRequest) = jamCall().joinRoom(request)
    suspend fun getRoomState(request: GetRoomStateRequest) = jamCall().getRoomState(request)
    // Collection owns the RPC; cancelling its coroutine cancels the underlying stream.
    override fun connect(events: Flow<ClientEvent>): Flow<ServerEvent> = jam.connect(events)
    suspend fun getAccount() = libraryCall().getAccount(GetAccountRequest.getDefaultInstance())
    suspend fun updatePreferences(request: UpdatePreferencesRequest) = libraryCall().updatePreferences(request)
    suspend fun saveRoom(request: SaveRoomRequest) = libraryCall().saveRoom(request)
    suspend fun getSavedRoom(request: GetSavedRoomRequest) = libraryCall().getSavedRoom(request)
    suspend fun listSavedRooms() = libraryCall().listSavedRooms(ListSavedRoomsRequest.getDefaultInstance())
    suspend fun deleteSavedRoom(request: DeleteSavedRoomRequest) = libraryCall().deleteSavedRoom(request)
    suspend fun openSavedRoom(request: OpenSavedRoomRequest) = libraryCall().openSavedRoom(request)

    /** Nonblocking; releases streams immediately. Do not wait for termination on Android's main thread. */
    override fun close() { channel.shutdownNow() }
    companion object {
        /** Explicit trust anchor for a selected development server; normal hostname/TLS checks remain. */
        fun openWithCertificate(endpoint: ServerEndpoint, tokens: AccessTokenSource, certificate: TrustedCertificate): JamRpcClient =
            JamRpcClient(secureChannelBuilder(endpoint).sslSocketFactory(certificate.socketFactory()).build(), tokens)
        fun open(endpoint: ServerEndpoint, tokens: AccessTokenSource): JamRpcClient {
            return JamRpcClient(secureChannelBuilder(endpoint).build(), tokens)
        }
    }
}

/** Shared by the production factory and TLS tests; server policy requires TLS 1.3. */
internal fun secureChannelBuilder(endpoint: ServerEndpoint): OkHttpChannelBuilder =
    OkHttpChannelBuilder.forAddress(endpoint.host, endpoint.port)
        .useTransportSecurity()
        .tlsConnectionSpec(arrayOf("TLSv1.3"), arrayOf(
            "TLS_AES_128_GCM_SHA256", "TLS_AES_256_GCM_SHA384", "TLS_CHACHA20_POLY1305_SHA256",
        ))
        .maxInboundMessageSize(1024 * 1024)
        .maxInboundMetadataSize(16 * 1024)
        .disableRetry()
