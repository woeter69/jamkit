package dev.jamkit.android.audio

import android.content.Context
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import androidx.media3.common.AudioAttributes
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.exoplayer.ExoPlayer
import java.io.File
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/** Main-thread confined ExoPlayer adapter with bounded, original local WAV assets. */
class Media3DemoProvider(context: Context) : AudioProvider {
    private val directory = File(context.cacheDir, "demo-audio-v1").apply { mkdirs() }
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val player = ExoPlayer.Builder(context.applicationContext).build().apply {
        setAudioAttributes(AudioAttributes.DEFAULT, true)
        setHandleAudioBecomingNoisy(true)
    }
    private val mutable = MutableStateFlow(PlaybackSnapshot())
    override val state = mutable.asStateFlow()
    override val capabilities = ProviderCapabilities(seeking = true, bestEffortDeadline = true)
    private var start: Job? = null
    private var generation = 0L
    private var closed = false

    init {
        player.addListener(object : Player.Listener {
            override fun onEvents(player: Player, events: Player.Events) { publish() }
            override fun onPlayerError(error: PlaybackException) {
                mutable.value = mutable.value.copy(status = PlaybackStatus.Failed, error = "Audio playback failed")
            }
        })
        scope.launch { while (isActive) { publish(); delay(100) } }
    }
    override fun search(query: String) = DemoCatalog.search(query)
    override fun resolve(id: String) = DemoCatalog.find(id)

    override suspend fun prepare(id: String) = withContext(Dispatchers.Main.immediate) {
        check(!closed)
        val track = resolve(id)
        start?.cancel()
        generation++
        val expected = generation
        player.pause()
        player.stop()
        mutable.value = PlaybackSnapshot(track = track, status = PlaybackStatus.Preparing, durationMillis = track.durationMillis)
        try {
            withTimeout(10_000) {
                val file = renderFile(track)
                ensureActive()
                if (expected == generation) {
                    player.setMediaItem(MediaItem.fromUri(android.net.Uri.fromFile(file)))
                    awaitReady()
                    publish()
                }
            }
        } catch (timeout: TimeoutCancellationException) {
            if (expected == generation) {
                player.stop()
                mutable.value = mutable.value.copy(status = PlaybackStatus.Failed, error = "Audio preparation timed out")
            }
        } catch (cancelled: CancellationException) {
            if (expected == generation) { player.stop(); mutable.value = PlaybackSnapshot() }
            throw cancelled
        } catch (error: Exception) {
            if (expected == generation) mutable.value = mutable.value.copy(status = PlaybackStatus.Failed, error = "Audio could not be prepared")
        }
    }

    private suspend fun renderFile(track: DemoTrack): File = withContext(Dispatchers.IO) {
        val target = File(directory, track.id.removePrefix("demo:") + ".wav")
        val expectedBytes = 44 + track.durationMillis * WaveAudio.sampleRate / 1000 * 2
        if (!target.isFile || target.length() != expectedBytes) {
            val temp = File.createTempFile(target.name, ".tmp", directory)
            try {
                val ioContext = currentCoroutineContext()
                temp.outputStream().buffered().use { WaveAudio.write(track, it) { ioContext.ensureActive() } }
                ensureActive()
                check(temp.renameTo(target)) { "Cannot store demo audio" }
            } finally { temp.delete() }
        }
        target
    }

    private suspend fun awaitReady() = suspendCancellableCoroutine<Unit> { continuation ->
        val listener = object : Player.Listener {
            override fun onPlaybackStateChanged(playbackState: Int) {
                if (playbackState == Player.STATE_READY && continuation.isActive) {
                    player.removeListener(this)
                    continuation.resume(Unit)
                }
            }
            override fun onPlayerError(error: PlaybackException) {
                player.removeListener(this)
                if (continuation.isActive) continuation.resumeWithException(error)
            }
        }
        player.addListener(listener)
        continuation.invokeOnCancellation { Handler(Looper.getMainLooper()).post { player.removeListener(listener) } }
        player.prepare()
    }

    override fun playAt(elapsedRealtimeNanos: Long, positionMillis: Long) {
        if (closed || mutable.value.track == null || mutable.value.status == PlaybackStatus.Preparing || mutable.value.status == PlaybackStatus.Failed) return
        require(positionMillis >= 0)
        val localNow = SystemClock.elapsedRealtimeNanos()
        require(elapsedRealtimeNanos >= 0 && elapsedRealtimeNanos <= localNow + 30_000_000_000L) { "Local start deadline exceeds the 30-second window" }
        val duration = mutable.value.durationMillis
        val expected = generation
        start?.cancel()
        start = scope.launch {
            val wait = elapsedRealtimeNanos - SystemClock.elapsedRealtimeNanos()
            if (wait > 0) delay((wait + 999_999) / 1_000_000)
            if (expected != generation || closed) return@launch
            val late = ((SystemClock.elapsedRealtimeNanos() - elapsedRealtimeNanos) / 1_000_000).coerceAtLeast(0)
            val position = positionMillis.coerceAtMost(duration) + late.coerceAtMost(duration)
            if (position >= duration) {
                player.seekTo(duration)
                mutable.value = mutable.value.copy(status = PlaybackStatus.Ended, positionMillis = duration)
            } else {
                player.seekTo(position)
                player.play()
            }
        }
    }
    override fun pause() {
        if (closed) return
        start?.cancel()
        player.pause()
        publish()
    }
    override fun seek(positionMillis: Long) {
        if (closed || mutable.value.track == null) return
        start?.cancel()
        player.seekTo(positionMillis.coerceIn(0, mutable.value.durationMillis))
        publish()
    }
    private fun publish() {
        if (closed || mutable.value.track == null || mutable.value.status == PlaybackStatus.Failed) return
        val duration = mutable.value.track!!.durationMillis
        val status = when {
            player.playbackState == Player.STATE_ENDED -> PlaybackStatus.Ended
            player.playbackState == Player.STATE_BUFFERING -> PlaybackStatus.Preparing
            player.isPlaying -> PlaybackStatus.Playing
            player.playbackState == Player.STATE_READY -> if (player.currentPosition > 0) PlaybackStatus.Paused else PlaybackStatus.Ready
            else -> mutable.value.status
        }
        mutable.value = mutable.value.copy(status = status, positionMillis = player.currentPosition.coerceIn(0, duration), durationMillis = duration, observedElapsedNanos = SystemClock.elapsedRealtimeNanos())
    }
    override fun close() {
        if (closed) return
        closed = true
        generation++
        scope.cancel()
        player.release()
    }
}
