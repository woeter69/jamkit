package dev.jamkit.android.room

import android.content.Context
import appljamkit.v1.Events.ClientEvent
import appljamkit.v1.Room.*
import dev.jamkit.android.BuildConfig
import dev.jamkit.android.audio.*
import dev.jamkit.network.*
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.StateFlow

interface JamBinding : AutoCloseable {
    val roomState: StateFlow<RoomSessionState>
    val audioState: StateFlow<SyncPlaybackState>
    suspend fun run()
    suspend fun submit(command: ClientEvent): CommandSubmission
    suspend fun acknowledgeUncertain(requestId: String): Boolean
    suspend fun setForeground(active: Boolean)
    suspend fun resume()
    suspend fun retryConnection(): Boolean
}
interface JamConnection : AutoCloseable {
    suspend fun identity(): GetIdentityResponse
    suspend fun create(name: String, collaborative: Boolean): CreateRoomResponse
    suspend fun join(code: String): JoinRoomResponse
    fun bind(roomId: String, participantId: String, provider: AudioProvider): JamBinding
}
fun interface JamConnector {
    suspend fun open(endpoint: ServerEndpoint, token: String, certificate: TrustedCertificate?): JamConnection
}

/** Session-only development credentials. A production browser sign-in flow remains a separate stage. */
internal class DevelopmentConnector(context: Context) : JamConnector {
    private val application = context.applicationContext
    override suspend fun open(endpoint: ServerEndpoint, token: String, certificate: TrustedCertificate?): JamConnection {
        check(BuildConfig.DEBUG) { "Development connection is disabled" }
        PlatformTls.prepare()
        val tokens = MemoryAccessTokens().apply { replace(token) }
        val opened = java.util.concurrent.atomic.AtomicReference<JamRpcClient?>()
        val client = try {
            withContext(Dispatchers.Default) {
                (if (certificate == null) JamRpcClient.open(endpoint, tokens)
                else JamRpcClient.openWithCertificate(endpoint, tokens, certificate)).also { opened.set(it) }
            }
        } catch (error: Throwable) { opened.get()?.close(); tokens.clear(); throw error }
        return RpcJamConnection(client, tokens) { rpc, room, participant, provider -> nativeBinding(rpc, room, participant, provider, application) }
    }
}

internal class RpcJamConnection(
    private val client: JamRpcClient,
    private val tokens: MemoryAccessTokens,
    private val bindingFactory: (JamRpcClient, String, String, AudioProvider) -> JamBinding,
) : JamConnection {
    override suspend fun identity() = client.getIdentity()
    override suspend fun create(name: String, collaborative: Boolean) = client.createRoom(CreateRoomRequest.newBuilder().setName(name).setCollaborativePlayback(collaborative).build())
    override suspend fun join(code: String) = client.joinRoom(JoinRoomRequest.newBuilder().setInviteCode(code).build())
    override fun bind(roomId: String, participantId: String, provider: AudioProvider) = bindingFactory(client, roomId, participantId, provider)
    override fun close() { tokens.clear(); client.close() }
}

private fun nativeBinding(client: JamRpcClient, roomId: String, participantId: String, provider: AudioProvider, context: Context): JamBinding {
    val native = AndroidJamPlayback(client, roomId, participantId, provider, context)
    return object : JamBinding {
        override val roomState = native.session.state
        override val audioState = native.state
        override suspend fun run() = native.run()
        override suspend fun submit(command: ClientEvent) = native.session.submit(command)
        override suspend fun acknowledgeUncertain(requestId: String) = native.session.acknowledgeUncertain(requestId)
        override suspend fun setForeground(active: Boolean) = native.setForeground(active)
        override suspend fun resume() = native.resume()
        override suspend fun retryConnection() = native.retryConnection()
        override fun close() = native.close()
    }
}
