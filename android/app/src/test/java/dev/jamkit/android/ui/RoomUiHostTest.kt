package dev.jamkit.android.ui

import android.graphics.Bitmap
import android.graphics.Canvas
import android.view.View
import androidx.compose.ui.platform.LocalView
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.junit4.StateRestorationTester
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.text.AnnotatedString
import appljamkit.v1.Events.*
import appljamkit.v1.Playback.PlaybackState
import appljamkit.v1.Playback.PlaybackStatus as RemoteStatus
import appljamkit.v1.Queue.*
import dev.jamkit.android.audio.*
import dev.jamkit.android.room.*
import dev.jamkit.network.*
import java.io.File
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/** Host Android/Compose checks with explicit test fixtures; these are not device screenshots. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w360dp-h800dp-notnight")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class RoomUiHostTest {
    @get:Rule val compose = createComposeRule()
    private lateinit var view: View
    private class Actions : JamActions {
        val calls = mutableListOf<String>()
        var token = ""
        override fun connect(host: String, port: String, token: String, certificate: TrustedCertificate?) { this.token = token; calls.add("connect:$host:$port") }
        override fun create(name: String, collaborative: Boolean) { calls.add("create:$name:$collaborative") }
        override fun join(code: String) { calls.add("join:$code") }
        override fun leave(disconnect: Boolean) { calls.add("leave:$disconnect") }
        override fun clearProblem() { calls.add("dismiss") }
        override fun acknowledgeUncertain() { calls.add("review") }
        override fun resumeLocal() { calls.add("resume") }
        override fun reconnectRoom() { calls.add("reconnect") }
        override fun addTrack(id: String) { calls.add("add:$id") }
        override fun playQueue(id: String, automatic: Boolean) { calls.add("play:$id:$automatic") }
        override fun removeQueue(id: String) { calls.add("remove:$id") }
        override fun vote(id: String) { calls.add("vote:$id") }
        override fun move(id: String, position: Int) { calls.add("move:$id:$position") }
        override fun collaborative(enabled: Boolean) { calls.add("collaborative:$enabled") }
        override fun transfer(id: String) { calls.add("host:$id") }
        override fun removeParticipant(id: String) { calls.add("remove-person:$id") }
        override fun endRoom() { calls.add("end") }
    }
    private fun fixture(guest: Boolean = false, uncertain: Boolean = false): JamState {
        val queue = QueueState.newBuilder().apply { DemoCatalog.tracks.forEachIndexed { index, track ->
            addItems(QueueItem.newBuilder().setId("item-$index").setProvider("demo").setTrackId(track.id).setAddedBy("host").setDurationMillis(track.durationMillis).setVotes(index))
        } }.build()
        val room = RoomState.newBuilder().setRoomId("room").setName("Evening demo").setHostId("host")
            .addParticipantIds("host").addParticipantIds("guest").setQueue(queue)
            .setPlayback(PlaybackState.newBuilder().setTrackId(DemoCatalog.tracks[0].id).setQueueItemId("item-0").setProvider("demo").setStatus(RemoteStatus.PLAYBACK_STATUS_PLAYING)).build()
        return JamState(phase = JamPhase.InRoom, server = "localhost:7443", participantId = if (guest) "guest" else "host", roomId = "room",
            room = RoomSessionState(connection = RoomConnection.Ready, room = room,
                command = if (uncertain) CommandOutcome("unknown", CommandStatus.Uncertain) else null),
            audio = SyncPlaybackState(phase = SyncPlaybackPhase.Playing))
    }
    private fun render(state: JamState, actions: Actions) {
        compose.setContent { view = LocalView.current; JamkitTheme { Surface(Modifier.fillMaxSize()) { JamRoomScreen(state, actions, {}) } } }
    }
    private fun capture(name: String) {
        val path = File("build/host-ui-captures/$name.png").apply { parentFile?.mkdirs() }
        // Compose captureToImage forces a redraw that is unsupported by Robolectric (#8071).
        // Draw the already measured Android view using native graphics; this is host evidence only.
        compose.runOnIdle {
            val bitmap = Bitmap.createBitmap(view.width, view.height, Bitmap.Config.ARGB_8888)
            view.draw(Canvas(bitmap))
            path.outputStream().use { check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
        }
        assertTrue(path.length() > 1000)
    }
    @Test fun unavailableSignInExplainsLocalPlayerAndDevelopmentPath() {
        val actions = Actions(); render(JamState(), actions)
        compose.onNodeWithText("Create a Jam").assertIsNotEnabled()
        compose.onNodeWithText("Account sign-in is not configured in this build. The local player works without an account.").assertIsDisplayed()
        compose.onNodeWithText("Development connection").assertIsDisplayed()
        capture("robolectric-offline-phone")
    }
    @Test fun tokenIsMaskedAndClearedAfterConnect() {
        val actions = Actions(); render(JamState(), actions)
        compose.onNodeWithText("Development connection").performClick()
        compose.onNodeWithText("Access token").performScrollTo().performTextInput("test-token")
        compose.onNodeWithText("Connect to server").performScrollTo().performClick()
        assertEquals("test-token", actions.token)
        compose.onNodeWithText("Access token").assert(SemanticsMatcher.expectValue(SemanticsProperties.EditableText, AnnotatedString("")))
        assertEquals(listOf("connect:127.0.0.1:7443"), actions.calls)
    }
    @Test fun tokenIsNotSavedAcrossStateRestoration() {
        val actions = Actions()
        val restore = StateRestorationTester(compose)
        restore.setContent { view = LocalView.current; JamkitTheme { Surface(Modifier.fillMaxSize()) { JamRoomScreen(JamState(), actions, {}) } } }
        compose.onNodeWithText("Development connection").performClick()
        compose.onNodeWithText("Access token").performScrollTo().performTextInput("test-token")
        restore.emulateSavedInstanceStateRestore()
        compose.onNodeWithText("Access token").performScrollTo().assert(SemanticsMatcher.expectValue(SemanticsProperties.EditableText, AnnotatedString("")))
        assertTrue(actions.calls.isEmpty())
    }
    @Test fun readyFormsSendActualNameAndInvite() {
        val actions = Actions(); render(JamState(phase = JamPhase.Ready, participantId = "host", server = "localhost:7443"), actions)
        compose.onNodeWithText("Room name").performTextInput("Evening")
        compose.onNodeWithText("Create a Jam").performClick()
        assertEquals("create:Evening:false", actions.calls.last())
        compose.onNodeWithText("Invite code").performScrollTo().performTextInput("INVITE")
        compose.onNodeWithText("Join a Jam").performScrollTo().performClick()
        assertEquals("join:INVITE", actions.calls.last())
        capture("robolectric-entry-phone")
    }
    @Test fun hostQueueActionsAndRoomEndConfirmationWork() {
        val actions = Actions(); render(fixture(), actions)
        compose.onNodeWithContentDescription("Play Copper lines").performScrollTo().performClick()
        assertEquals("play:item-0:false", actions.calls.last())
        compose.onNodeWithContentDescription("Move Copper lines up").assertIsNotEnabled()
        compose.onNodeWithContentDescription("Vote for Copper lines").performClick()
        assertEquals("vote:item-0", actions.calls.last())
        compose.onNode(hasScrollToIndexAction()).performScrollToNode(hasText("End Jam"))
        compose.onNodeWithText("End Jam").performClick()
        compose.onNodeWithText("End this Jam for everyone?").assertIsDisplayed()
        assertFalse(actions.calls.contains("end"))
        compose.onNodeWithText("End for everyone").performClick()
        assertEquals("end", actions.calls.last())
    }
    @Test fun guestsCannotDrivePlaybackOrRemoveTheHostsTracks() {
        val actions = Actions(); render(fixture(guest = true), actions)
        compose.onNodeWithContentDescription("Play Copper lines").performScrollTo().assertIsNotEnabled()
        compose.onNodeWithContentDescription("Remove Copper lines").assertIsNotEnabled()
        compose.onNodeWithContentDescription("Vote for Copper lines").assertIsEnabled()
        capture("robolectric-guest-queue-phone")
    }
    @Test fun recoveredUncertaintyBlocksQueueAndRequiresExplicitReview() {
        val actions = Actions(); render(fixture(uncertain = true), actions)
        compose.onNodeWithText("Continue with this room state").performScrollTo().performClick()
        assertEquals(listOf("review"), actions.calls)
        compose.onNodeWithContentDescription("Play Copper lines").performScrollTo().assertIsNotEnabled()
    }
    @Test @Config(qualifiers = "w360dp-h800dp-night", fontScale = 1.3f)
    fun darkLargeTextRoomRemainsScrollableAndLeaveIsReachable() {
        val actions = Actions(); render(fixture(), actions)
        compose.onNodeWithText("Leave Jam").assertIsDisplayed()
        capture("robolectric-room-dark-large-phone")
        compose.onNode(hasScrollToIndexAction()).performScrollToNode(hasText("End Jam"))
        compose.onNodeWithText("End Jam").assertIsDisplayed()
        compose.onNode(hasScrollToIndexAction()).performScrollToNode(hasText("Leave Jam"))
        compose.onNodeWithText("Leave Jam").performClick()
        assertEquals("leave:false", actions.calls.last())
    }
    @Test @Config(qualifiers = "w840dp-h800dp-land-night")
    fun expandedShellUsesRailAndRendersRoomFromActualStateInput() {
        val actions = Actions()
        compose.setContent { view = LocalView.current; JamkitTheme { JamkitApp(PlaybackSnapshot(), {}, {}, {}, {}, fixture(), actions) } }
        compose.onNodeWithText("Jam").performClick()
        compose.onNodeWithText("Evening demo").assertIsDisplayed()
        capture("robolectric-room-expanded")
    }
    @Test fun exhaustedConnectionHasExplicitReconnectAndKeepsUncertaintyReviewDisabled() {
        val actions = Actions()
        var state by androidx.compose.runtime.mutableStateOf(fixture(uncertain = true).let { it.copy(audio = SyncPlaybackState(phase = SyncPlaybackPhase.Disconnected), room = it.room!!.copy(connection = RoomConnection.WaitingForRetry, failure = RoomFailure.RetryLimit)) })
        compose.setContent { view = LocalView.current; JamkitTheme { Surface(Modifier.fillMaxSize()) { JamRoomScreen(state, actions, {}) } } }
        compose.onNodeWithText("Reconnect to Jam").assertIsEnabled().performClick()
        assertEquals(listOf("reconnect"), actions.calls)
        capture("robolectric-reconnect-phone")
        compose.runOnIdle { state = state.copy(room = state.room!!.copy(connection = RoomConnection.Reconnecting)) }
        compose.onNodeWithText("Reconnect to Jam").assertDoesNotExist()
        compose.onNode(SemanticsMatcher.keyIsDefined(SemanticsProperties.ProgressBarRangeInfo)).assertIsDisplayed()
        compose.onNode(hasScrollToIndexAction()).performScrollToNode(hasText("Continue with this room state"))
        compose.onNodeWithText("Continue with this room state").assertIsNotEnabled()
        compose.runOnIdle { state = state.copy(audio = SyncPlaybackState(phase = SyncPlaybackPhase.WaitingForClock), room = state.room!!.copy(connection = RoomConnection.Ready, failure = null)) }
        compose.onNodeWithText("Reconnect to Jam").assertDoesNotExist()
        compose.onNodeWithText("Continue with this room state").assertIsEnabled()
        capture("robolectric-recovered-uncertainty")
    }
    @Test fun terminalAuthenticationFailureDoesNotOfferRoomRetry() {
        val state = fixture().let { it.copy(room = it.room!!.copy(connection = RoomConnection.Failed, failure = RoomFailure.Authentication)) }
        render(state, Actions())
        compose.onNodeWithText("Reconnect to Jam").assertDoesNotExist()
        compose.onNodeWithText("Leave Jam").assertIsEnabled()
    }

    @Test @Config(qualifiers = "w360dp-h800dp-night", fontScale = 1.3f)
    fun pausedReconnectAndLeaveAreReachableWithDarkLargeText() {
        val actions = Actions()
        val state = fixture(uncertain = true).let { it.copy(audio = SyncPlaybackState(phase = SyncPlaybackPhase.Disconnected),
            room = it.room!!.copy(connection = RoomConnection.WaitingForRetry, failure = RoomFailure.RetryLimit)) }
        render(state, actions)
        compose.onNodeWithText("Reconnect to Jam").assertIsDisplayed().assertIsEnabled().performClick()
        compose.onNodeWithText("Leave Jam").assertIsDisplayed().assertIsEnabled()
        assertEquals(listOf("reconnect"), actions.calls)
        capture("robolectric-reconnect-dark-large-phone")
    }

    @Test fun listenReconnectStartsExplicitRecoveryAndOpensJamForReview() {
        val actions = Actions()
        val state = fixture(uncertain = true).let { it.copy(audio = SyncPlaybackState(phase = SyncPlaybackPhase.Disconnected),
            room = it.room!!.copy(connection = RoomConnection.WaitingForRetry, failure = RoomFailure.RetryLimit)) }
        compose.setContent { view = LocalView.current; JamkitTheme {
            JamkitApp(PlaybackSnapshot(track = DemoCatalog.tracks[0], status = PlaybackStatus.Paused, durationMillis = 30_000), {}, {}, {}, {}, state, actions)
        } }
        compose.onNodeWithText("Reconnect to Jam").performScrollTo().performClick()
        assertEquals(listOf("reconnect"), actions.calls)
        compose.onNodeWithText("The room connection is paused. Reconnect to recover the current queue and playback.").assertIsDisplayed()
    }

    @Test fun listenUncertaintyOpensJamReviewWithoutRetryingOrSendingCommands() {
        val actions = Actions()
        compose.setContent { view = LocalView.current; JamkitTheme {
            JamkitApp(PlaybackSnapshot(track = DemoCatalog.tracks[0], status = PlaybackStatus.Paused, durationMillis = 30_000), {}, {}, {}, {}, fixture(uncertain = true), actions)
        } }
        compose.onNodeWithText("Review Jam").performScrollTo().performClick()
        assertTrue(actions.calls.isEmpty())
        compose.onNode(hasScrollToIndexAction()).performScrollToNode(hasText("Continue with this room state"))
        compose.onNodeWithText("Continue with this room state").assertIsEnabled().performClick()
        assertEquals(listOf("review"), actions.calls)
    }

}
