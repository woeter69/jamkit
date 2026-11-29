package dev.jamkit.android.audio

import kotlinx.coroutines.flow.StateFlow

enum class PlaybackStatus { Idle, Preparing, Ready, Playing, Paused, Ended, Failed }
data class PlaybackSnapshot(
    val track: TrackMetadata? = null,
    val status: PlaybackStatus = PlaybackStatus.Idle,
    val positionMillis: Long = 0,
    val durationMillis: Long = 0,
    val error: String? = null,
    val observedElapsedNanos: Long? = null,
)
data class ProviderCapabilities(val seeking: Boolean, val bestEffortDeadline: Boolean)

/** Provider-neutral local operations. Deadline dispatch does not promise audible alignment. */
interface AudioProvider {
    val state: StateFlow<PlaybackSnapshot>
    val capabilities: ProviderCapabilities
    fun search(query: String): List<TrackMetadata>
    fun resolve(id: String): TrackMetadata
    suspend fun prepare(id: String)
    fun playAt(elapsedRealtimeNanos: Long, positionMillis: Long)
    fun pause()
    fun seek(positionMillis: Long)
    fun close()
}
