package dev.jamkit.android.ui

import android.content.Intent
import android.app.Application
import androidx.test.core.app.ApplicationProvider
import org.robolectric.Shadows
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import appljamkit.v1.Events.RoomState
import dev.jamkit.android.audio.PlaybackSnapshot
import dev.jamkit.android.invite.*
import dev.jamkit.android.room.*
import dev.jamkit.network.*
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w360dp-h800dp-notnight")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class InvitationUiHostTest {
    @get:Rule val compose = createComposeRule()
    private val link = InviteLink.create(ServerEndpoint("localhost", 7443), "0123456789abcdef0123456789abcdef")
    private fun room(expired: Boolean = false, connected: Boolean = true) = JamState(phase = JamPhase.InRoom,
        server = "localhost:7443", participantId = "host", roomId = "room", inviteCode = link.code,
        inviteExpiresUnixNanos = (System.currentTimeMillis() + if (expired) -1000 else 3_600_000) * 1_000_000,
        room = RoomSessionState(connection = if (connected) RoomConnection.Ready else RoomConnection.Reconnecting,
            room = RoomState.newBuilder().setRoomId("room").setName("Evening demo").setHostId("host").addParticipantIds("host").build()))
    private fun render(state: JamState, incoming: IncomingInvitation? = null, dismiss: () -> Unit = {}, join: () -> Unit = {}) {
        compose.setContent { JamkitTheme { Surface(Modifier.fillMaxSize()) { JamRoomScreen(state, null, {}, invitation = incoming, dismissInvitation = dismiss, joinInvitation = join) } } }
    }
    @Test fun launcherStaysOnListenAndNewInvitationNavigatesOnceWithoutTakingOverLaterTabChoice() {
        var incoming by mutableStateOf<IncomingInvitation?>(null)
        var state by mutableStateOf(JamState())
        compose.setContent { JamkitTheme { JamkitApp(PlaybackSnapshot(), {}, {}, {}, {}, state, invitation = incoming) } }
        compose.onNodeWithText("Local listening").assertIsDisplayed()
        compose.runOnIdle { incoming = IncomingInvitation("first", link) }
        compose.onNodeWithText("Jam invitation").assertIsDisplayed()
        compose.onNodeWithText("Join invited Jam").assertIsNotEnabled()
        compose.onNodeWithText("Listen").performClick()
        compose.runOnIdle { state = state.copy(phase = JamPhase.Ready, server = "localhost:7443") }
        compose.onNodeWithText("Local listening").assertIsDisplayed()
        compose.runOnIdle { incoming = IncomingInvitation("second", link) }
        compose.onNodeWithText("Jam invitation").assertIsDisplayed()
    }
    @Test fun matchingReadyConnectionRequiresExplicitConfirmation() {
        var joins = 0
        render(JamState(phase = JamPhase.Ready, server = "localhost:7443"), IncomingInvitation("one", link), join = { joins++ })
        assertEquals(0, joins)
        compose.onNodeWithText("Join invited Jam").assertIsEnabled().performClick()
        assertEquals(1, joins)
    }
    @Test fun differentServerCannotJoinOrSilentlyChangeConnection() {
        render(JamState(phase = JamPhase.Ready, server = "other.example:7443"), IncomingInvitation("one", link))
        compose.onNodeWithText("Join invited Jam").assertIsNotEnabled()
        compose.onNodeWithText("You are connected to a different server. Disconnect, then connect to the invited server before joining.").assertIsDisplayed()
    }
    @Test fun invalidInputHasDismissWithoutDisplayingRawUntrustedUri() {
        var dismissed = false
        render(JamState(), IncomingInvitation("invalid", null), dismiss = { dismissed = true })
        compose.onNodeWithText("This invitation link is invalid. Ask the host for a new link or enter the invite code.").assertIsDisplayed()
        compose.onNodeWithText("Dismiss invitation").performClick()
        assertTrue(dismissed)
    }
    @Test fun activeRoomRequiresLeavingBeforeInvitationJoin() {
        render(room(), IncomingInvitation("one", link))
        compose.onNodeWithText("Join invited Jam").assertIsNotEnabled()
        compose.onNodeWithText("Leave your current Jam before joining this invitation.").assertIsDisplayed()
    }
    @Test fun shareUsesNativeChooserWithExactLinkCodeAndServer() {
        render(room())
        compose.onNodeWithText("Share invite").performScrollTo().performClick()
        val chooser = Shadows.shadowOf(ApplicationProvider.getApplicationContext<Application>()).nextStartedActivity
        assertEquals(Intent.ACTION_CHOOSER, chooser.action)
        val send = chooser.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java)!!
        assertEquals(Intent.ACTION_SEND, send.action); assertEquals("text/plain", send.type)
        assertEquals("Join my Jam: ${link.encode()}\nInvite code: ${link.code}\nServer: localhost:7443", send.getStringExtra(Intent.EXTRA_TEXT))
    }
    @Test fun expiredInviteDisablesShareAndQr() {
        render(room(expired = true))
        compose.onNodeWithText("Show QR code").performScrollTo().assertIsNotEnabled()
        compose.onNodeWithText("Share invite").assertIsNotEnabled()
        compose.onNodeWithText("This invitation has expired. Ask the host to create a new Jam.").assertIsDisplayed()
    }
    @Test fun reconnectingRoomDoesNotSharePotentiallyStaleInvite() {
        render(room(connected = false))
        compose.onNodeWithText("Show QR code").performScrollTo().assertIsNotEnabled()
        compose.onNodeWithText("Invitation sharing will be available when the room reconnects.").assertIsDisplayed()
    }
    @Test fun endedRoomExplainsRevocationInsteadOfPromisingReconnection() {
        val ended = room().let { it.copy(room = it.room!!.copy(connection = RoomConnection.Ended)) }
        render(ended)
        compose.onNodeWithText("Show QR code").performScrollTo().assertIsNotEnabled()
        compose.onNodeWithText("This Jam has ended. Its invitation can no longer be used.").assertIsDisplayed()
    }
}
