package dev.jamkit.android

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import org.junit.Rule
import org.junit.Test

class PlayerScreenTest {
    @get:Rule val compose = createAndroidComposeRule<MainActivity>()
    @Test fun librarySearchAndLocalPlayback() {
        compose.onNodeWithText("Library").performClick()
        compose.onNodeWithText("Search demo tracks").performTextInput("Blue")
        compose.onNodeWithText("Blue hour").performClick()
        compose.onNodeWithText("Blue hour").assertIsDisplayed()
        compose.waitUntil(30_000) { compose.onAllNodesWithText("Pause").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("Pause").performClick()
        compose.onNodeWithText("Play").assertIsDisplayed()
    }
    @Test fun roomControlsExplainUnavailableState() {
        compose.onNodeWithText("Jam").performClick()
        compose.onNodeWithText("Create a Jam").assertIsNotEnabled()
        compose.onNodeWithText("Join a Jam").assertIsNotEnabled()
        compose.onNodeWithText("Account sign-in is not configured in this build. The local player works without an account.").assertIsDisplayed()
    }
}
