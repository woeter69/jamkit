package dev.jamkit.android

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.content.pm.PackageManager
import androidx.lifecycle.ViewModelProvider
import androidx.test.core.app.ApplicationProvider
import dev.jamkit.android.room.JamPhase
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class InvitationActivityHostTest {
    private val link = "jamkit://join/0123456789abcdef?host=localhost&port=7443"
    private fun incoming(value: String = link) = Intent(Intent.ACTION_VIEW, Uri.parse(value)).addCategory(Intent.CATEGORY_BROWSABLE)
    @Test fun manifestRoutesBrowsableInvitationToMainActivity() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val resolved = context.packageManager.resolveActivity(incoming(), PackageManager.MATCH_DEFAULT_ONLY)
        assertEquals(MainActivity::class.java.name, resolved?.activityInfo?.name)
    }
    @Test fun coldAndWarmIntentsPopulateInboxWithoutConnectingOrPlaying() {
        val controller = Robolectric.buildActivity(MainActivity::class.java, incoming()).setup()
        try {
            val model = ViewModelProvider(controller.get())[PlayerViewModel::class.java]
            assertEquals("0123456789abcdef", model.jam.invitations.state.value!!.link!!.code)
            assertEquals(JamPhase.Offline, model.jam.state.value.phase)
            assertNull(model.playback.value.track)
            assertNull(controller.get().intent.data)
            controller.newIntent(incoming("jamkit://join/second?host=other.example&port=7443"))
            assertEquals("second", model.jam.invitations.state.value!!.link!!.code)
            assertEquals(JamPhase.Offline, model.jam.state.value.phase)
            controller.newIntent(incoming("jamkit://join/%00?host=localhost&port=7443"))
            assertNull(model.jam.invitations.state.value!!.link)
        } finally { controller.pause().stop().destroy() }
    }
    @Test fun consumedIntentIsNotReplayedWhenActivityRecreates() {
        val controller = Robolectric.buildActivity(MainActivity::class.java, incoming()).setup()
        try {
            val model = ViewModelProvider(controller.get())[PlayerViewModel::class.java]
            model.jam.invitations.dismiss(model.jam.invitations.state.value!!.id)
            controller.recreate()
            val recreated = ViewModelProvider(controller.get())[PlayerViewModel::class.java]
            assertNull(recreated.jam.invitations.state.value)
            assertEquals(JamPhase.Offline, recreated.jam.state.value.phase)
        } finally { controller.pause().stop().destroy() }
    }
}
