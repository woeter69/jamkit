package dev.jamkit.android.ui

import android.graphics.Bitmap
import android.graphics.Canvas
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import appljamkit.v1.Events.RoomState
import com.google.zxing.*
import com.google.zxing.common.HybridBinarizer
import dev.jamkit.android.invite.*
import dev.jamkit.android.room.*
import dev.jamkit.network.*
import java.io.File
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.ExperimentalCoroutinesApi
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/** Render and decode under one fixed native host window/font configuration. */
@OptIn(ExperimentalTestApi::class, ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w360dp-h800dp-night", fontScale = 1.3f)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class InvitationQrHostTest {
    @get:Rule val compose = createComposeRule(effectContext = StandardTestDispatcher())
    private val link = InviteLink.create(ServerEndpoint("localhost", 7443), "0123456789abcdef0123456789abcdef")
    private fun room() = JamState(phase = JamPhase.InRoom, server = "localhost:7443", participantId = "host", roomId = "room", inviteCode = link.code,
        inviteExpiresUnixNanos = (System.currentTimeMillis() + 3_600_000) * 1_000_000,
        room = RoomSessionState(connection = RoomConnection.Ready,
            room = RoomState.newBuilder().setRoomId("room").setName("Evening demo").setHostId("host").addParticipantIds("host").build()))
    @Test
    fun renderedQrDecodesToExactLinkAndDisappearsAfterExpiryOrConnectionLoss() {
        var state by mutableStateOf(room())
        compose.setContent { JamkitTheme { Surface(Modifier.fillMaxSize()) { JamRoomScreen(state, null, {}) } } }
        compose.onNodeWithText("Show QR code").performScrollTo().performClick()
        compose.onNodeWithText("Invite with QR code").assertIsDisplayed()
        val description = "Jam invitation QR code. The server and invite code are also shown as text."
        try {
            compose.waitUntil(10_000) {
                compose.onAllNodesWithContentDescription(description).fetchSemanticsNodes().isNotEmpty()
            }
        } catch (error: Throwable) {
            throw AssertionError("QR not ready; now=${System.currentTimeMillis()}, expires=${state.inviteExpiresUnixNanos / 1_000_000}\n" + compose.onAllNodes(isRoot()).printToString(maxDepth = 12) + "\n" +
                Thread.getAllStackTraces().entries.filter { it.key.name.startsWith("DefaultDispatcher") }.joinToString("\n") { (thread, stack) -> thread.name + ": " + stack.take(12).joinToString("\n") }, error)
        }
        compose.onNodeWithContentDescription(description).assertIsDisplayed()
        lateinit var bitmap: Bitmap
        compose.runOnIdle {
            val root = org.robolectric.shadows.ShadowDialog.getLatestDialog().window!!.decorView
            bitmap = Bitmap.createBitmap(root.width, root.height, Bitmap.Config.ARGB_8888)
            root.draw(Canvas(bitmap))
            File("build/host-ui-captures/robolectric-invite-qr-dark-large.png").apply { parentFile!!.mkdirs() }
                .outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
        val pixels = IntArray(bitmap.width * bitmap.height)
        bitmap.getPixels(pixels, 0, bitmap.width, 0, 0, bitmap.width, bitmap.height)
        val decoded = MultiFormatReader().decode(BinaryBitmap(HybridBinarizer(RGBLuminanceSource(bitmap.width, bitmap.height, pixels))))
        assertEquals(link.encode(), decoded.text)
        compose.runOnIdle { state = state.copy(inviteExpiresUnixNanos = 0) }
        compose.onNodeWithText("Close").assertDoesNotExist()
        compose.onNodeWithText("Show QR code").assertIsNotEnabled()
        compose.runOnIdle { state = room() }
        compose.onNodeWithText("Show QR code").performScrollTo().performClick()
        compose.onNodeWithText("Invite with QR code").assertIsDisplayed()
        compose.runOnIdle { state = state.copy(room = state.room!!.copy(connection = RoomConnection.Reconnecting)) }
        compose.onNodeWithText("Close").assertDoesNotExist()
    }
}
