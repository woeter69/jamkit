package dev.jamkit.android.audio

import android.os.SystemClock
import android.content.Context
import android.util.Log
import dev.jamkit.android.room.defaultRouteChanges
import kotlinx.coroutines.flow.catch
import dev.jamkit.network.JamRpcClient
import dev.jamkit.network.RoomSession
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.*

/** One room binding. Join run() before reusing/releasing its exclusively owned media provider.
 * An internally supplied session must use Android elapsed realtime, as the public constructor does.
 */
class AndroidJamPlayback internal constructor(val session: RoomSession, provider: AudioProvider, context: Context) : AutoCloseable {
    constructor(client: JamRpcClient, roomId: String, participantId: String, provider: AudioProvider, context: Context) :
        this(RoomSession(client, roomId, participantId, nowNanos = SystemClock::elapsedRealtimeNanos), provider, context)
    private val application = context.applicationContext
    private val started = AtomicBoolean()
    private val closed = AtomicBoolean()
    private val controller = RoomPlaybackController(session, provider, SystemClock::elapsedRealtimeNanos)
    val state = controller.state
    suspend fun run() {
        check(started.compareAndSet(false, true)) { "AndroidJamPlayback is single-use" }
        if (closed.get()) return
        coroutineScope {
            val routes = launch(Dispatchers.Main.immediate) {
                defaultRouteChanges(application).catch { error ->
                    Log.w("Jamkit", "Default network monitoring unavailable; periodic clock sampling remains active", error)
                }.collect { controller.networkChanged() }
            }
            val audio = launch(Dispatchers.Main.immediate) { controller.run() }
            try { withContext(Dispatchers.Default) { session.run() } }
            finally {
                controller.close()
                withContext(NonCancellable) { routes.cancelAndJoin(); audio.cancelAndJoin() }
            }
        }
    }
    suspend fun setForeground(foreground: Boolean) = withContext(Dispatchers.Main.immediate) {
        if (!closed.get()) controller.setForeground(foreground)
    }
    suspend fun retryConnection(): Boolean = withContext(Dispatchers.Main.immediate) {
        !closed.get() && session.retryConnection()
    }
    suspend fun resume() = withContext(Dispatchers.Main.immediate) {
        if (!closed.get()) controller.resume()
    }
    override fun close() { closed.set(true); controller.close(); session.close() }
}
