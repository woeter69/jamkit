package dev.jamkit.android

import android.app.Application
import android.os.SystemClock
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import dev.jamkit.android.audio.*
import dev.jamkit.android.room.*
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch

class PlayerViewModel(application: Application) : AndroidViewModel(application) {
    private val provider: AudioProvider = Media3DemoProvider(application)
    val playback = provider.state
    private var selection: Job? = null
    val jam = JamCoordinator(viewModelScope, DevelopmentConnector(application), provider) {
        selection?.cancelAndJoin(); selection = null; provider.pause()
    }
    fun select(id: String) {
        if (jam.state.value.ownsPlayer) { jam.addTrack(id); return }
        selection?.cancel()
        selection = viewModelScope.launch {
            provider.prepare(id)
            if (playback.value.status != PlaybackStatus.Failed) provider.playAt(SystemClock.elapsedRealtimeNanos(), 0)
        }
    }
    fun toggle() {
        if (jam.state.value.ownsPlayer) { jam.toggle(); return }
        val state = playback.value
        when {
            state.track == null -> select(DemoCatalog.tracks.first().id)
            state.status == PlaybackStatus.Failed -> select(state.track.id)
            state.status == PlaybackStatus.Playing -> provider.pause()
            state.status == PlaybackStatus.Ended -> provider.playAt(SystemClock.elapsedRealtimeNanos(), 0)
            else -> provider.playAt(SystemClock.elapsedRealtimeNanos(), state.positionMillis)
        }
    }
    fun skip(delta: Int) {
        if (jam.state.value.ownsPlayer) { jam.skip(delta); return }
        val index = DemoCatalog.tracks.indexOfFirst { it.id == playback.value.track?.id }.coerceAtLeast(0)
        select(DemoCatalog.tracks[Math.floorMod(index + delta, DemoCatalog.tracks.size)].id)
    }
    fun seek(position: Long) { if (jam.state.value.ownsPlayer) jam.seek(position) else provider.seek(position) }
    fun pauseForBackground() { selection?.cancel(); provider.pause(); jam.setForeground(false) }
    fun foreground() { jam.setForeground(true) }
    override fun onCleared() { selection?.cancel(); jam.close(); provider.close() }
}
