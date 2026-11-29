package dev.jamkit.android.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.dp
import dev.jamkit.android.R
import dev.jamkit.android.audio.*
import dev.jamkit.android.room.*
import dev.jamkit.android.invite.IncomingInvitation
import appljamkit.v1.Playback.PlaybackStatus as RemoteStatus
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import kotlin.math.PI
import kotlin.math.sin

private enum class Destination(val label: Int, val icon: ImageVector) {
    Listen(R.string.listen, Icons.Default.Headphones),
    Library(R.string.library, Icons.Default.LibraryMusic),
    Jam(R.string.jam, Icons.Default.Group),
}
@OptIn(ExperimentalMaterial3Api::class)
@Composable fun JamkitApp(
    playback: PlaybackSnapshot,
    select: (String) -> Unit,
    toggle: () -> Unit,
    skip: (Int) -> Unit,
    seek: (Long) -> Unit,
    jam: JamState = JamState(),
    jamActions: JamActions? = null,
    invitation: IncomingInvitation? = null,
    dismissInvitation: () -> Unit = {},
    joinInvitation: () -> Unit = {},
) {
    var destination by rememberSaveable { mutableIntStateOf(0) }
    var handledInvitation by rememberSaveable { mutableStateOf<String?>(null) }
    LaunchedEffect(invitation?.id) {
        if (invitation != null && handledInvitation != invitation.id) {
            handledInvitation = invitation.id; destination = 2
        }
    }
    val savedScreens = rememberSaveableStateHolder()
    BackHandler(enabled = destination != 0) { destination = 0 }
    BoxWithConstraints(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.surface)) {
        val expanded = maxWidth >= 600.dp
        Row {
            if (expanded) NavigationRail(Modifier.windowInsetsPadding(WindowInsets.safeDrawing.only(WindowInsetsSides.Start + WindowInsetsSides.Vertical))) {
                Spacer(Modifier.height(24.dp))
                Destination.entries.forEachIndexed { index, target ->
                    NavigationRailItem(destination == index, { destination = index }, { Icon(target.icon, null) }, label = { Text(stringResource(target.label)) })
                }
            }
            Scaffold(
                modifier = Modifier.weight(1f).imePadding(),
                topBar = { TopAppBar(title = { Text(stringResource(R.string.app_name)) }) },
                bottomBar = {
                    if (!expanded) NavigationBar {
                        Destination.entries.forEachIndexed { index, target ->
                            NavigationBarItem(destination == index, { destination = index }, { Icon(target.icon, null) }, label = { Text(stringResource(target.label)) })
                        }
                    }
                },
            ) { padding ->
                Box(Modifier.fillMaxSize().padding(padding), contentAlignment = Alignment.TopCenter) {
                    savedScreens.SaveableStateProvider(destination) { when (Destination.entries[destination]) {
                        Destination.Listen -> ListenScreen(playback, select, toggle, skip, seek, jam, jamActions?.let { actions -> { actions.reconnectRoom(); destination = 2 } }, { destination = 2 }, Modifier.widthIn(max = 720.dp))
                        Destination.Library -> LibraryScreen(playback.track?.id, { select(it); destination = if (jam.ownsPlayer) 2 else 0 }, jam, Modifier.widthIn(max = 840.dp))
                        Destination.Jam -> JamRoomScreen(jam, jamActions, { destination = 1 }, Modifier.widthIn(max = 840.dp), invitation, dismissInvitation, joinInvitation)
                    } }
                }
            }
        }
    }
}

@Composable private fun ListenScreen(state: PlaybackSnapshot, select: (String) -> Unit, toggle: () -> Unit, skip: (Int) -> Unit, seek: (Long) -> Unit, jam: JamState, reconnect: (() -> Unit)?, reviewJam: () -> Unit, modifier: Modifier) {
    val track = state.track
    val remote = jam.room?.room?.playback
    val roomActive = jam.phase == JamPhase.InRoom
    val sharedPause = remote?.status in setOf(RemoteStatus.PLAYBACK_STATUS_PLAYING, RemoteStatus.PLAYBACK_STATUS_SCHEDULED, RemoteStatus.PLAYBACK_STATUS_PREPARING)
    val controls = if (jam.ownsPlayer) jam.canControl else true
    val canToggle = controls && (!jam.ownsPlayer || remote?.trackId?.isNotEmpty() == true || jam.room?.room?.queue?.itemsCount?.let { it > 0 } == true)
    val queue = jam.room?.room?.queue?.itemsList.orEmpty()
    val index = queue.indexOfFirst { it.id == remote?.queueItemId }
    BoxWithConstraints(modifier.fillMaxSize()) {
        val scale = LocalDensity.current.fontScale
        val desiredCover = when {
            track != null && maxHeight < 600.dp -> if (scale > 1.15f) 0.dp else 64.dp
            scale > 1.15f && maxHeight < 600.dp -> 80.dp
            else -> maxHeight * (if (maxHeight > 700.dp) .32f else .25f)
        }
        val coverSize = minOf(maxWidth - 48.dp, desiredCover, 300.dp)
        LazyColumn(Modifier.fillMaxSize(), horizontalAlignment = Alignment.CenterHorizontally, contentPadding = PaddingValues(start = 24.dp, end = 24.dp, bottom = 32.dp)) {
            item {
                Column(Modifier.fillMaxWidth().padding(top = 8.dp, bottom = 16.dp)) {
                    Text(stringResource(if (roomActive) R.string.shared_listening else R.string.local_listening), style = MaterialTheme.typography.headlineMedium)
                    Text(if (roomActive) jam.room?.room?.name.orEmpty().ifEmpty { stringResource(R.string.jam_room) } else stringResource(R.string.offline_label), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            if (coverSize > 0.dp) item { DemoArtwork(track?.id ?: DemoCatalog.tracks.first().id, Modifier.size(coverSize)) }
            item {
                Column(Modifier.fillMaxWidth().padding(top = 16.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(track?.title ?: stringResource(R.string.choose_track), style = MaterialTheme.typography.headlineMedium)
                    Text(stringResource(R.string.original_audio), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    if (track != null) {
                        val status = when (state.status) {
                            PlaybackStatus.Idle, PlaybackStatus.Ready -> R.string.ready
                            PlaybackStatus.Preparing -> R.string.preparing
                            PlaybackStatus.Playing -> R.string.playing
                            PlaybackStatus.Paused -> R.string.paused
                            PlaybackStatus.Ended -> R.string.finished
                            PlaybackStatus.Failed -> R.string.playback_failed
                        }
                        Text(stringResource(status), Modifier.padding(top = 12.dp).semantics { liveRegion = LiveRegionMode.Polite }, style = MaterialTheme.typography.bodyMedium)
                        var scrubbing by remember(track.id) { mutableStateOf<Float?>(null) }
                        val value = scrubbing ?: state.positionMillis.toFloat()
                        val positionLabel = stringResource(R.string.playback_position)
                        Slider(
                            value = value.coerceIn(0f, state.durationMillis.toFloat().coerceAtLeast(1f)),
                            onValueChange = { scrubbing = it },
                            onValueChangeFinished = { scrubbing?.let { seek(it.toLong()) }; scrubbing = null },
                            valueRange = 0f..state.durationMillis.toFloat().coerceAtLeast(1f),
                            enabled = controls && state.status != PlaybackStatus.Preparing && state.status != PlaybackStatus.Failed,
                            modifier = Modifier.fillMaxWidth().padding(top = 16.dp).semantics { contentDescription = positionLabel },
                        )
                        Text(stringResource(R.string.timing, formatTime(value.toLong()), formatTime(state.durationMillis)), style = MaterialTheme.typography.labelLarge)
                    }
                    Row(Modifier.fillMaxWidth().padding(top = 16.dp), horizontalArrangement = Arrangement.Center, verticalAlignment = Alignment.CenterVertically) {
                        IconButton({ skip(-1) }, Modifier.size(56.dp), enabled = controls && (!jam.ownsPlayer || index > 0)) { Icon(Icons.Default.SkipPrevious, stringResource(R.string.previous)) }
                        Button(toggle, Modifier.padding(horizontal = 16.dp).heightIn(min = 56.dp), enabled = canToggle && (jam.ownsPlayer || state.status != PlaybackStatus.Preparing)) {
                            if (state.status == PlaybackStatus.Preparing && !jam.ownsPlayer) CircularProgressIndicator(Modifier.size(22.dp), strokeWidth = 2.dp)
                            else {
                                Icon(if (if (roomActive) sharedPause else state.status == PlaybackStatus.Playing) Icons.Default.Pause else Icons.Default.PlayArrow, null)
                                Spacer(Modifier.width(8.dp))
                                Text(stringResource(if (roomActive) { if (sharedPause) R.string.pause else R.string.play } else if (state.status == PlaybackStatus.Playing) R.string.pause else if (state.status == PlaybackStatus.Failed) R.string.retry else R.string.play))
                            }
                        }
                        IconButton({ skip(1) }, Modifier.size(56.dp), enabled = controls && (!jam.ownsPlayer || (if (index < 0) queue.isNotEmpty() else index + 1 < queue.size))) { Icon(Icons.Default.SkipNext, stringResource(R.string.next)) }
                    }
                    if (jam.ownsPlayer && !jam.canControl) Text(stringResource(when {
                        jam.room?.command?.status == dev.jamkit.network.CommandStatus.Uncertain -> R.string.uncertain_description
                        jam.room?.command?.status == dev.jamkit.network.CommandStatus.Pending -> R.string.command_pending
                        jam.room?.connection != dev.jamkit.network.RoomConnection.Ready -> R.string.wait_for_room
                        else -> R.string.host_controls
                    }), Modifier.padding(top = 16.dp), style = MaterialTheme.typography.bodyMedium)
                    if (jam.room?.connection == dev.jamkit.network.RoomConnection.WaitingForRetry)
                        OutlinedButton({ reconnect?.invoke() }, enabled = reconnect != null, modifier = Modifier.padding(top = 12.dp)) { Text(stringResource(R.string.reconnect_jam)) }
                    else if (jam.room?.connection == dev.jamkit.network.RoomConnection.Failed || jam.room?.command?.status == dev.jamkit.network.CommandStatus.Uncertain)
                        TextButton(reviewJam, Modifier.padding(top = 12.dp)) { Text(stringResource(R.string.review_jam)) }
                    if (track == null) Text(stringResource(if (jam.ownsPlayer) R.string.add_from_library else R.string.listen_description), Modifier.padding(top = 16.dp), style = MaterialTheme.typography.bodyLarge)
                    Text(stringResource(R.string.foreground_notice), Modifier.padding(top = 20.dp, bottom = 24.dp), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            if (track == null && !jam.ownsPlayer) items(DemoCatalog.tracks, key = { it.id }) { TrackRow(it, false) { select(it.id) } }
        }
    }
}

@Composable private fun LibraryScreen(selected: String?, select: (String) -> Unit, jam: JamState, modifier: Modifier) {
    var query by rememberSaveable { mutableStateOf("") }
    val tracks = remember(query) { DemoCatalog.search(query) }
    LazyColumn(modifier.fillMaxSize(), contentPadding = PaddingValues(24.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        item { Text(stringResource(R.string.demo_library), style = MaterialTheme.typography.headlineMedium) }
        item { Text(stringResource(if (jam.ownsPlayer) R.string.library_queue_hint else R.string.listen_description), color = MaterialTheme.colorScheme.onSurfaceVariant) }
        item { OutlinedTextField(query, { query = it }, Modifier.fillMaxWidth().padding(vertical = 16.dp), label = { Text(stringResource(R.string.search_tracks)) }, singleLine = true, leadingIcon = { Icon(Icons.Default.Search, null) }) }
        if (tracks.isEmpty()) item {
            Text(stringResource(R.string.nothing_found), style = MaterialTheme.typography.titleLarge)
            Text(stringResource(R.string.clear_search))
            TextButton({ query = "" }) { Text(stringResource(R.string.reset_search)) }
        }
        items(tracks, key = { it.id }) { TrackRow(it, it.id == selected, enabled = !jam.ownsPlayer || jam.canMutate) { select(it.id) } }
        item { Text(stringResource(R.string.musickit_unavailable), Modifier.padding(top = 24.dp), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant) }
    }
}
@Composable private fun TrackRow(track: TrackMetadata, selected: Boolean, enabled: Boolean = true, select: () -> Unit) {
    val suffix = stringResource(R.string.original_audio)
    Surface(onClick = select, enabled = enabled, modifier = Modifier.fillMaxWidth().semantics { this.selected = selected }, shape = RoundedCornerShape(12.dp), color = if (selected) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surface) {
        Row(Modifier.padding(vertical = 12.dp, horizontal = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            DemoArtwork(track.id, Modifier.size(56.dp))
            Column(Modifier.weight(1f).padding(horizontal = 16.dp)) {
                Text(track.title, style = MaterialTheme.typography.titleMedium)
                Text(stringResource(R.string.track_duration, suffix, formatTime(track.durationMillis)), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Icon(if (selected) Icons.Default.GraphicEq else Icons.Default.PlayArrow, null, tint = MaterialTheme.colorScheme.primary)
        }
    }
}
/** Original geometric cover motif; decorative, not a diagnostic waveform. */
@Composable private fun DemoArtwork(id: String, modifier: Modifier = Modifier) {
    val palette = when (id) {
        "demo:blue-hour" -> Color(0xFF233D69) to Color(0xFFB8CBFF)
        "demo:slow-orbit" -> Color(0xFF214D43) to Color(0xFFB9E7D6)
        else -> Color(0xFF8A1F35) to Color(0xFFFFC8CF)
    }
    Canvas(modifier.clip(RoundedCornerShape(16.dp)).background(palette.first)) {
        repeat(5) { row ->
            val path = Path()
            val y = size.height * (.25f + row * .125f)
            for (step in 0..100) {
                val x = size.width * step / 100
                val wave = sin(step / 100.0 * PI * 2 + row * .6).toFloat() * size.height * .08f
                if (step == 0) path.moveTo(x, y + wave) else path.lineTo(x, y + wave)
            }
            drawPath(path, palette.second.copy(alpha = .5f + row * .1f), style = Stroke(size.width * .012f, cap = StrokeCap.Round))
        }
    }
}
internal fun formatTime(millis: Long): String {
    val seconds = millis.coerceAtLeast(0) / 1000
    return "%d:%02d".format(seconds / 60, seconds % 60)
}
