package dev.jamkit.android.ui

import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.input.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.jamkit.android.BuildConfig
import dev.jamkit.android.R
import dev.jamkit.android.audio.*
import dev.jamkit.android.room.*
import dev.jamkit.android.invite.IncomingInvitation
import dev.jamkit.network.*
import kotlinx.coroutines.*

@Composable fun JamRoomScreen(state: JamState, actions: JamActions?, browse: () -> Unit, modifier: Modifier = Modifier,
    invitation: IncomingInvitation? = null, dismissInvitation: () -> Unit = {}, joinInvitation: () -> Unit = {}) {
    var development by rememberSaveable { mutableStateOf(false) }
    var ending by remember { mutableStateOf(false) }
    var details by rememberSaveable { mutableStateOf(false) }
    var automatic by rememberSaveable(state.roomId) { mutableStateOf(false) }
    BackHandler(enabled = development && state.phase == JamPhase.Offline) { development = false }
    if (ending) AlertDialog(onDismissRequest = { ending = false }, title = { Text(stringResource(R.string.end_jam_title)) },
        text = { Text(stringResource(R.string.end_jam_description)) },
        confirmButton = { TextButton({ ending = false; actions?.endRoom() }) { Text(stringResource(R.string.end_jam_confirm)) } },
        dismissButton = { TextButton({ ending = false }) { Text(stringResource(R.string.cancel)) } })
    val busy = state.phase in setOf(JamPhase.Connecting, JamPhase.Creating, JamPhase.Joining, JamPhase.Leaving)
    LazyColumn(modifier.fillMaxSize(), contentPadding = PaddingValues(24.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        item {
            Text(if (state.phase == JamPhase.InRoom) state.room?.room?.name.orEmpty().ifBlank { stringResource(R.string.jam_room) }
                else stringResource(R.string.jam_heading), style = MaterialTheme.typography.headlineMedium)
        }
        if (invitation != null) item { IncomingInvitationPanel(invitation, state, dismissInvitation, joinInvitation) }
        if (state.problem != null) item {
            Text(stringResource(problemText(state.problem)), Modifier.semantics { liveRegion = LiveRegionMode.Polite }, color = MaterialTheme.colorScheme.error)
            TextButton({ actions?.clearProblem() }) { Text(stringResource(R.string.dismiss)) }
        }
        if (busy) item {
            LinearProgressIndicator(Modifier.fillMaxWidth())
            Text(stringResource(when (state.phase) {
                JamPhase.Connecting -> R.string.connect_progress
                JamPhase.Creating -> R.string.create_progress
                JamPhase.Joining -> R.string.join_progress
                else -> R.string.leave_progress
            }), Modifier.padding(top = 8.dp).semantics { liveRegion = LiveRegionMode.Polite })
            if (state.phase == JamPhase.Connecting) TextButton({ actions?.leave(true) }) { Text(stringResource(R.string.cancel_connection)) }
        }
        when (state.phase) {
            JamPhase.Offline -> {
                item { Text(stringResource(R.string.jam_description), style = MaterialTheme.typography.bodyLarge) }
                item { Text(stringResource(R.string.sign_in_unavailable), color = MaterialTheme.colorScheme.onSurfaceVariant) }
                item { Button({}, Modifier.fillMaxWidth(), enabled = false) { Text(stringResource(R.string.create_jam)) } }
                item { OutlinedButton({}, Modifier.fillMaxWidth(), enabled = false) { Text(stringResource(R.string.join_jam)) } }
                if (BuildConfig.DEBUG && actions != null) {
                    item { TextButton({ development = !development }) { Text(stringResource(R.string.development_connection)) } }
                    if (development) item { DevelopmentForm(actions) }
                }
            }
            JamPhase.Ready -> {
                item {
                    Text(stringResource(R.string.connected_as, state.participantId), style = MaterialTheme.typography.bodyLarge)
                    Text(state.server, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                if (actions != null && invitation?.link == null) item { RoomEntryForms(actions) }
                item { TextButton({ actions?.leave(true) }) { Text(stringResource(R.string.disconnect_server)) } }
            }
            JamPhase.InRoom -> {
                item {
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(stringResource(roomConnectionText(state.room?.connection)), Modifier.semantics { liveRegion = LiveRegionMode.Polite }, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        if (state.room?.connection in setOf(RoomConnection.Connecting, RoomConnection.Recovering, RoomConnection.Reconnecting))
                            LinearProgressIndicator(Modifier.fillMaxWidth())
                        if (state.room?.connection == RoomConnection.WaitingForRetry)
                            Button({ actions?.reconnectRoom() }, enabled = actions != null) { Text(stringResource(R.string.reconnect_jam)) }
                        TextButton({ actions?.leave() }) { Text(stringResource(R.string.leave_jam)) }
                    }
                }
                if (state.inviteCode.isNotEmpty()) item { RoomInvitation(state) }
                item {
                    Text(stringResource(R.string.local_audio_heading), style = MaterialTheme.typography.titleMedium)
                    Text(stringResource(syncText(state.audio.phase)), Modifier.padding(top = 4.dp).semantics { liveRegion = LiveRegionMode.Polite })
                    if (state.audio.phase in setOf(SyncPlaybackPhase.Failed, SyncPlaybackPhase.Paused) && state.room?.connection == RoomConnection.Ready)
                        TextButton({ actions?.resumeLocal() }) { Text(stringResource(R.string.retry_local)) }
                }
                state.room?.command?.let { command ->
                    when (command.status) {
                        CommandStatus.Pending -> item { Text(stringResource(R.string.command_pending), Modifier.semantics { liveRegion = LiveRegionMode.Polite }) }
                        CommandStatus.Uncertain -> item {
                            Text(stringResource(R.string.uncertain_title), style = MaterialTheme.typography.titleMedium)
                            Text(stringResource(R.string.uncertain_description), Modifier.padding(top = 8.dp))
                            Button({ actions?.acknowledgeUncertain() }, enabled = state.room.connection == RoomConnection.Ready) { Text(stringResource(R.string.accept_recovered)) }
                        }
                        CommandStatus.Rejected -> item { Text(stringResource(if (command.errorCode == "STALE_STATE") R.string.command_stale else R.string.command_rejected), color = MaterialTheme.colorScheme.error) }
                        else -> Unit
                    }
                }
                item {
                    HorizontalDivider(Modifier.padding(bottom = 20.dp))
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(stringResource(R.string.queue_heading), Modifier.weight(1f), style = MaterialTheme.typography.titleLarge)
                        TextButton(browse, enabled = state.canMutate) { Text(stringResource(R.string.add_tracks)) }
                    }
                }
                val queue = state.room?.room?.queue?.itemsList.orEmpty()
                if (queue.isEmpty()) item { Text(stringResource(R.string.queue_empty)); Text(stringResource(R.string.add_from_library), color = MaterialTheme.colorScheme.onSurfaceVariant) }
                else {
                    if (state.canControl) item { ToggleLine(stringResource(R.string.next_selection_auto), automatic) { automatic = it } }
                    if (state.room?.room?.playback?.autoAdvance == true) item { Text(stringResource(R.string.automatic_active), style = MaterialTheme.typography.bodySmall) }
                    itemsIndexed(queue, key = { _, item -> item.id }) { index, item ->
                        val track = DemoCatalog.tracks.firstOrNull { it.id == item.trackId }
                        val title = track?.title ?: item.trackId
                        Column(Modifier.fillMaxWidth().padding(vertical = 8.dp)) {
                            Text(title, style = MaterialTheme.typography.titleMedium)
                            Text(stringResource(R.string.queue_credit, item.addedBy, pluralStringResource(R.plurals.queue_votes, item.votes, item.votes)), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                IconButton({ actions?.playQueue(item.id, automatic) }, enabled = state.canControl && item.provider == "demo" && track != null) { Icon(Icons.Default.PlayArrow, stringResource(R.string.play_track, title)) }
                                IconButton({ actions?.vote(item.id) }, enabled = state.canMutate) { Icon(Icons.Default.ThumbUp, stringResource(R.string.vote_track, title)) }
                                IconButton({ actions?.move(item.id, index - 1) }, enabled = state.canControl && index > 0) { Icon(Icons.Default.KeyboardArrowUp, stringResource(R.string.move_track_up, title)) }
                                IconButton({ actions?.move(item.id, index + 1) }, enabled = state.canControl && index < queue.lastIndex) { Icon(Icons.Default.KeyboardArrowDown, stringResource(R.string.move_track_down, title)) }
                                IconButton({ actions?.removeQueue(item.id) }, enabled = state.canMutate && (state.host || item.addedBy == state.participantId)) { Icon(Icons.Default.DeleteOutline, stringResource(R.string.remove_track, title)) }
                            }
                        }
                    }
                    item { Text(stringResource(R.string.queue_once), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                }
                item { HorizontalDivider(Modifier.padding(vertical = 12.dp)); Text(stringResource(R.string.people_heading), style = MaterialTheme.typography.titleLarge) }
                itemsIndexed(state.room?.room?.participantIdsList.orEmpty(), key = { _, id -> id }) { _, id ->
                    var menu by remember { mutableStateOf(false) }
                    Row(Modifier.fillMaxWidth().heightIn(min = 64.dp), verticalAlignment = Alignment.CenterVertically) {
                        Column(Modifier.weight(1f)) {
                            Text(if (id == state.participantId) stringResource(R.string.you_label, id) else id, style = MaterialTheme.typography.bodyLarge, maxLines = 2, overflow = TextOverflow.Ellipsis)
                            Text(stringResource(if (id == state.room?.room?.hostId) R.string.host_role else R.string.guest_role), color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
                        }
                        if (state.host && id != state.participantId) Box {
                            IconButton({ menu = true }, enabled = state.canMutate) { Icon(Icons.Default.MoreVert, stringResource(R.string.participant_actions, id)) }
                            DropdownMenu(menu, { menu = false }) {
                                DropdownMenuItem({ Text(stringResource(R.string.make_host)) }, { menu = false; actions?.transfer(id) })
                                DropdownMenuItem({ Text(stringResource(R.string.remove_participant)) }, { menu = false; actions?.removeParticipant(id) })
                            }
                        }
                    }
                }
                if (state.host) item {
                    HorizontalDivider(Modifier.padding(vertical = 16.dp))
                    Text(stringResource(R.string.host_settings), style = MaterialTheme.typography.titleLarge)
                    ToggleLine(stringResource(R.string.guests_control), state.room?.room?.collaborativePlayback == true, enabled = state.canMutate) { actions?.collaborative(it) }
                    OutlinedButton({ ending = true }, enabled = state.canMutate, colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error)) { Text(stringResource(R.string.end_jam)) }
                }
                item {
                    TextButton({ details = !details }) { Text(stringResource(if (details) R.string.hide_timing else R.string.timing_details)) }
                    if (details) {
                        Text(pluralStringResource(R.plurals.clock_sampling, state.room?.clockSamples ?: 0, state.room?.clockSamples ?: 0), style = MaterialTheme.typography.bodySmall)
                        state.room?.clock?.let { clock ->
                            Text(stringResource(R.string.clock_rtt, clock.roundTripNanos / 1_000_000.0), style = MaterialTheme.typography.bodySmall)
                            Text(stringResource(R.string.clock_uncertainty, clock.uncertaintyNanos / 1_000_000.0), style = MaterialTheme.typography.bodySmall)
                        }
                        Text(stringResource(R.string.seek_requests, state.audio.corrections), style = MaterialTheme.typography.bodySmall)
                    }
                }
            }
            else -> Unit
        }
        item { HorizontalDivider(Modifier.padding(top = 16.dp)); Text(stringResource(R.string.musickit_unavailable), Modifier.padding(top = 16.dp, bottom = 16.dp), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant) }
    }
}

@Composable private fun DevelopmentForm(actions: JamActions) {
    var host by rememberSaveable { mutableStateOf("127.0.0.1") }
    var port by rememberSaveable { mutableStateOf("7443") }
    var token by remember { mutableStateOf("") }
    var certificate by remember { mutableStateOf<TrustedCertificate?>(null) }
    var reading by remember { mutableStateOf(false) }
    var invalidCertificate by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) scope.launch {
            reading = true; invalidCertificate = false
            try {
                certificate = withContext(Dispatchers.IO) {
                    context.contentResolver.openInputStream(uri)?.use { stream ->
                        val bytes = ByteArray(TrustedCertificate.MAX_BYTES + 1)
                        var count = 0
                        while (count < bytes.size) {
                            val read = stream.read(bytes, count, bytes.size - count)
                            if (read < 0) break
                            if (read == 0) throw IllegalArgumentException("Empty read")
                            count += read
                        }
                        TrustedCertificate.parse(bytes.copyOf(count))
                    } ?: throw IllegalArgumentException("Certificate unavailable")
                }
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (_: Exception) { certificate = null; invalidCertificate = true }
            finally { reading = false }
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(stringResource(R.string.development_hint), style = MaterialTheme.typography.bodyMedium)
        OutlinedTextField(host, { host = it }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.server_host)) }, singleLine = true, keyboardOptions = KeyboardOptions(autoCorrectEnabled = false, keyboardType = KeyboardType.Uri))
        OutlinedTextField(port, { if (it.length <= 5 && it.all(Char::isDigit)) port = it }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.server_port)) }, singleLine = true, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number))
        OutlinedTextField(token, { if (it.length <= 4096) token = it }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.access_token)) }, singleLine = true, visualTransformation = PasswordVisualTransformation(), keyboardOptions = KeyboardOptions(autoCorrectEnabled = false, keyboardType = KeyboardType.Password, imeAction = ImeAction.Done))
        Text(stringResource(if (certificate == null) R.string.system_trust else R.string.certificate_selected), style = MaterialTheme.typography.bodySmall)
        certificate?.let { SelectionContainer { Text(it.sha256, style = MaterialTheme.typography.bodySmall) } }
        TextButton({ picker.launch(arrayOf("application/x-x509-ca-cert", "application/pkix-cert", "application/octet-stream", "text/plain")) }, enabled = !reading) { Text(stringResource(R.string.select_certificate)) }
        if (certificate != null || invalidCertificate) TextButton({ certificate = null; invalidCertificate = false }) { Text(stringResource(R.string.remove_certificate)) }
        if (reading) Text(stringResource(R.string.certificate_reading))
        if (invalidCertificate) Text(stringResource(R.string.certificate_error), color = MaterialTheme.colorScheme.error)
        Button({ val access = token; token = ""; actions.connect(host, port, access, certificate) }, Modifier.fillMaxWidth(), enabled = host.isNotBlank() && port.isNotEmpty() && token.isNotBlank() && !reading && !invalidCertificate) { Text(stringResource(R.string.connect_server)) }
    }
}

@Composable private fun RoomEntryForms(actions: JamActions) {
    var name by rememberSaveable { mutableStateOf("") }
    var code by rememberSaveable { mutableStateOf("") }
    var collaborative by rememberSaveable { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(stringResource(R.string.create_heading), style = MaterialTheme.typography.titleLarge)
        OutlinedTextField(name, { if (it.toByteArray().size <= 160) name = it }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.room_name)) }, singleLine = true)
        ToggleLine(stringResource(R.string.guests_control), collaborative) { collaborative = it }
        Text(stringResource(R.string.guests_queue), color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
        Button({ actions.create(name, collaborative) }, Modifier.fillMaxWidth(), enabled = name.isNotBlank()) { Text(stringResource(R.string.create_jam)) }
        HorizontalDivider(Modifier.padding(vertical = 16.dp))
        Text(stringResource(R.string.join_heading), style = MaterialTheme.typography.titleLarge)
        OutlinedTextField(code, { if (it.length <= 128) code = it }, Modifier.fillMaxWidth(), label = { Text(stringResource(R.string.invite_code)) }, singleLine = true, keyboardOptions = KeyboardOptions(autoCorrectEnabled = false))
        OutlinedButton({ actions.join(code) }, Modifier.fillMaxWidth(), enabled = code.isNotBlank()) { Text(stringResource(R.string.join_jam)) }
    }
}
@Composable private fun ToggleLine(label: String, value: Boolean, enabled: Boolean = true, change: (Boolean) -> Unit) {
    Row(Modifier.fillMaxWidth().heightIn(min = 56.dp).toggleable(value, enabled = enabled, role = Role.Switch, onValueChange = change), verticalAlignment = Alignment.CenterVertically) {
        Text(label, Modifier.weight(1f).padding(end = 12.dp), style = MaterialTheme.typography.bodyLarge)
        Switch(value, null, enabled = enabled)
    }
}
private fun roomConnectionText(connection: RoomConnection?) = when (connection) {
    RoomConnection.Ready -> R.string.room_ready
    RoomConnection.Recovering -> R.string.room_recovering
    RoomConnection.Reconnecting -> R.string.room_reconnecting
    RoomConnection.WaitingForRetry -> R.string.room_waiting_retry
    RoomConnection.Failed -> R.string.room_failed
    RoomConnection.Ended -> R.string.room_ended
    RoomConnection.Closed -> R.string.room_closed
    else -> R.string.room_connecting
}
private fun syncText(phase: SyncPlaybackPhase) = when (phase) {
    SyncPlaybackPhase.Disconnected -> R.string.sync_disconnected
    SyncPlaybackPhase.Background -> R.string.sync_background
    SyncPlaybackPhase.Idle -> R.string.sync_idle
    SyncPlaybackPhase.Preparing -> R.string.sync_preparing
    SyncPlaybackPhase.WaitingForClock -> R.string.sync_clock
    SyncPlaybackPhase.WaitingForSchedule -> R.string.sync_schedule
    SyncPlaybackPhase.Armed -> R.string.sync_armed
    SyncPlaybackPhase.Playing -> R.string.sync_playing
    SyncPlaybackPhase.Paused -> R.string.sync_paused
    SyncPlaybackPhase.Ended -> R.string.sync_ended
    SyncPlaybackPhase.Failed -> R.string.sync_failed
    SyncPlaybackPhase.Closed -> R.string.room_closed
}
private fun problemText(problem: JamProblem) = when (problem) {
    JamProblem.IncompatibleServer -> R.string.problem_incompatible
    JamProblem.UnsupportedTls -> R.string.problem_tls
    JamProblem.Endpoint -> R.string.problem_endpoint
    JamProblem.Credentials -> R.string.problem_credentials
    JamProblem.Certificate -> R.string.problem_certificate
    JamProblem.Connection -> R.string.problem_connection
    JamProblem.Authentication -> R.string.problem_auth
    JamProblem.Forbidden -> R.string.problem_forbidden
    JamProblem.Invite -> R.string.problem_invite
    JamProblem.Busy -> R.string.problem_busy
    JamProblem.Changed -> R.string.problem_changed
    JamProblem.Unsupported -> R.string.problem_unsupported
    JamProblem.UncertainCreation -> R.string.problem_create_uncertain
    JamProblem.Unexpected -> R.string.problem_unexpected
}
