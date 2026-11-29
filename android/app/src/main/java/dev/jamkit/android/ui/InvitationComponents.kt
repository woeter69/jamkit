package dev.jamkit.android.ui

import android.content.ActivityNotFoundException
import android.content.Intent
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Share
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.dp
import androidx.compose.ui.text.font.FontFamily
import dev.jamkit.android.R
import dev.jamkit.android.invite.*
import dev.jamkit.android.room.*
import dev.jamkit.network.*
import java.text.DateFormat
import java.util.Date
import kotlin.math.floor
import kotlinx.coroutines.*

@Composable internal fun IncomingInvitationPanel(incoming: IncomingInvitation, state: JamState, dismiss: () -> Unit, join: () -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(stringResource(R.string.invitation_heading), style = MaterialTheme.typography.titleLarge)
        val link = incoming.link
        if (link == null) Text(stringResource(R.string.invitation_invalid), color = MaterialTheme.colorScheme.error,
            modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
        else {
            Text(stringResource(R.string.invitation_server, link.endpoint.toString()))
            SelectionContainer { Text(link.code, style = MaterialTheme.typography.bodyLarge) }
            val matching = state.server == link.endpoint.toString()
            Text(stringResource(when {
                state.phase == JamPhase.InRoom -> R.string.invitation_leave_first
                state.phase in setOf(JamPhase.Connecting, JamPhase.Creating, JamPhase.Joining, JamPhase.Leaving) -> R.string.invitation_action_pending
                state.phase == JamPhase.Ready && !matching -> R.string.invitation_other_server
                state.phase == JamPhase.Ready -> R.string.invitation_confirm
                else -> R.string.invitation_connect_first
            }), color = MaterialTheme.colorScheme.onSurfaceVariant)
            Button(join, enabled = state.phase == JamPhase.Ready && matching) { Text(stringResource(R.string.join_invited_jam)) }
        }
        TextButton(dismiss) { Text(stringResource(R.string.dismiss_invitation)) }
        HorizontalDivider()
    }
}

@Composable internal fun RoomInvitation(state: JamState) {
    val link = remember(state.server, state.inviteCode) { InviteLink.forServer(state.server, state.inviteCode) }
    val now by produceState(System.currentTimeMillis(), state.inviteCode) {
        while (isActive) { value = System.currentTimeMillis(); delay(1000) }
    }
    val expiryMillis = state.inviteExpiresUnixNanos / 1_000_000
    val expired = expiryMillis <= now
    val available = link != null && !expired && state.room?.connection == RoomConnection.Ready
    var showQr by remember(state.inviteCode) { mutableStateOf(false) }
    var shareFailed by remember { mutableStateOf(false) }
    val context = LocalContext.current
    val shareText = stringResource(R.string.invite_share_text, link?.encode().orEmpty(), state.inviteCode, state.server)
    LaunchedEffect(available) { if (!available) showQr = false }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(stringResource(R.string.invite_code), style = MaterialTheme.typography.titleSmall)
        SelectionContainer { Text(state.inviteCode, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace) }
        Text(stringResource(R.string.invitation_server, state.server), style = MaterialTheme.typography.bodySmall)
        Text(if (expired) stringResource(R.string.invitation_expired) else stringResource(R.string.invitation_expires,
            DateFormat.getDateTimeInstance(DateFormat.SHORT, DateFormat.SHORT).format(Date(expiryMillis))),
            color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
        if (!available && !expired) Text(stringResource(if (state.room?.connection == RoomConnection.Ended) R.string.invitation_ended else R.string.invitation_wait), style = MaterialTheme.typography.bodySmall)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            TextButton({
                shareFailed = false
                try { context.startActivity(Intent.createChooser(Intent(Intent.ACTION_SEND).apply { type = "text/plain"; putExtra(Intent.EXTRA_TEXT, shareText) }, null)) }
                catch (_: ActivityNotFoundException) { shareFailed = true }
            }, enabled = available) {
                androidx.compose.material3.Icon(Icons.Default.Share, null)
                Spacer(Modifier.width(8.dp)); Text(stringResource(R.string.share_invite))
            }
            TextButton({ showQr = true }, enabled = available) { Text(stringResource(R.string.show_invite_qr)) }
        }
        if (shareFailed) Text(stringResource(R.string.invitation_share_failed), color = MaterialTheme.colorScheme.error,
            modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
    }
    if (showQr && available) InviteQrDialog(link) { showQr = false }
}

@Composable private fun InviteQrDialog(link: InviteLink, dismiss: () -> Unit) {
    var failed by remember(link) { mutableStateOf(false) }
    val qr by produceState<InviteQr?>(null, link) {
        try { value = withContext(Dispatchers.Default) { InviteQr.encode(link) } }
        catch (cancelled: CancellationException) { throw cancelled }
        catch (_: Exception) { failed = true }
    }
    val label = stringResource(R.string.invite_qr_description)
    AlertDialog(onDismissRequest = dismiss, title = { Text(stringResource(R.string.invite_qr_title)) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(stringResource(R.string.invite_qr_hint))
                val grid = qr
                if (failed) Text(stringResource(R.string.invite_qr_failed), color = MaterialTheme.colorScheme.error)
                else if (grid == null) CircularProgressIndicator()
                else Canvas(Modifier.fillMaxWidth().aspectRatio(1f).background(Color.White).semantics { contentDescription = label }) {
                    val cell = floor(size.minDimension / grid.size).coerceAtLeast(1f)
                    val x = floor((size.width - grid.size * cell) / 2)
                    val y = floor((size.height - grid.size * cell) / 2)
                    for (row in 0 until grid.size) for (column in 0 until grid.size) if (grid[column, row])
                        drawRect(Color.Black, Offset(x + column * cell, y + row * cell), Size(cell, cell))
                }
                Text(stringResource(R.string.invitation_server, link.endpoint.toString()), style = MaterialTheme.typography.bodySmall)
                SelectionContainer { Text(link.code, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace) }
            }
        }, confirmButton = { TextButton(dismiss) { Text(stringResource(R.string.close_invite_qr)) } })
}
