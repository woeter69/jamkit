package dev.jamkit.android

import android.os.Bundle
import android.content.Intent
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.compose.runtime.*
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.jamkit.android.ui.JamkitApp
import dev.jamkit.android.ui.JamkitTheme

class MainActivity : ComponentActivity() {
    private val player by viewModels<PlayerViewModel>()
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null) receiveInvitation(intent)
        enableEdgeToEdge()
        setContent {
            val state by player.playback.collectAsStateWithLifecycle()
            val jam by player.jam.state.collectAsStateWithLifecycle()
            val invitation by player.jam.invitations.state.collectAsStateWithLifecycle()
            val lifecycle = LocalLifecycleOwner.current.lifecycle
            DisposableEffect(lifecycle) {
                val observer = LifecycleEventObserver { _, event ->
                    if (event == Lifecycle.Event.ON_STOP && !isChangingConfigurations) player.pauseForBackground()
                    if (event == Lifecycle.Event.ON_START) player.foreground()
                }
                lifecycle.addObserver(observer)
                onDispose { lifecycle.removeObserver(observer) }
            }
            JamkitTheme { JamkitApp(state, player::select, player::toggle, player::skip, player::seek, jam, player.jam, invitation,
                { invitation?.let { player.jam.invitations.dismiss(it.id) } }, player.jam::joinPendingInvitation) }
        }
    }
    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        receiveInvitation(intent)
    }
    private fun receiveInvitation(incoming: Intent) {
        if (incoming.action != Intent.ACTION_VIEW) return
        player.jam.invitations.receive(incoming.dataString.orEmpty())
        // Do not replay a consumed incoming URI on configuration/process recreation.
        setIntent(Intent(incoming).setData(null))
    }
}
