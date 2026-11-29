package dev.jamkit.android.room

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import androidx.test.core.app.ApplicationProvider
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.collect
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowNetwork

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [26, 35])
class DefaultRouteMonitorTest {
    @Test fun defaultReplacementIgnoresDuplicatesAndLateLossOfOldNetwork() = runBlocking {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val manager = context.getSystemService(ConnectivityManager::class.java)
        val shadow = shadowOf(manager); shadow.setNetworkCallbacksEnabled(false); shadow.setStrictUnregistration(true)
        val seen = mutableListOf<Unit>()
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        val job = scope.launch { defaultRouteChanges(context).collect { seen.add(it) } }
        yield()
        val callback = shadow.networkCallbacks.single()
        val wifi = ShadowNetwork.newInstance(20); val cellular = ShadowNetwork.newInstance(21)
        callback.onAvailable(wifi); yield(); assertEquals(1, seen.size)
        callback.onAvailable(wifi); yield(); assertEquals(1, seen.size)
        callback.onAvailable(cellular); yield(); assertEquals(2, seen.size)
        callback.onLost(wifi); yield(); assertEquals(2, seen.size)
        callback.onLost(cellular); yield(); assertEquals(3, seen.size)
        callback.onLost(cellular); yield(); assertEquals(3, seen.size)
        job.cancelAndJoin(); assertTrue(shadow.networkCallbacks.isEmpty())
        callback.onAvailable(wifi); yield(); assertEquals(3, seen.size)
        scope.cancel()
    }
    @Test fun providedLinkPropertiesAreSnapshottedWithoutQueryingLiveConnectivityState() = runBlocking {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val manager = context.getSystemService(ConnectivityManager::class.java)
        val shadow = shadowOf(manager); shadow.setNetworkCallbacksEnabled(false)
        val seen = mutableListOf<Unit>()
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        val job = scope.launch { defaultRouteChanges(context).collect { seen.add(it) } }
        yield()
        val callback = shadow.networkCallbacks.single()
        val network = ShadowNetwork.newInstance(30)
        callback.onAvailable(network); yield(); assertEquals(1, seen.size)
        val properties = LinkProperties().apply { interfaceName = "wlan0"; mtu = 1500 }
        callback.onLinkPropertiesChanged(network, properties); yield(); assertEquals(1, seen.size)
        callback.onLinkPropertiesChanged(network, properties); yield(); assertEquals(1, seen.size)
        properties.mtu = 1400 // Reuse the callback object to detect accidental reference retention.
        callback.onLinkPropertiesChanged(network, properties); yield(); assertEquals(2, seen.size)
        callback.onLinkPropertiesChanged(ShadowNetwork.newInstance(31), LinkProperties()); yield(); assertEquals(2, seen.size)
        job.cancelAndJoin(); assertTrue(shadow.networkCallbacks.isEmpty()); scope.cancel()
    }
    @Test fun callbackBurstsStayBoundedWhileConsumerIsSuspended() = runBlocking {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val shadow = shadowOf(context.getSystemService(ConnectivityManager::class.java)); shadow.setNetworkCallbacksEnabled(false)
        val release = CompletableDeferred<Unit>(); var count = 0
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        val job = scope.launch { defaultRouteChanges(context).collect { count++; if (count == 1) release.await() } }
        yield()
        val callback = shadow.networkCallbacks.single()
        callback.onAvailable(ShadowNetwork.newInstance(1)); yield()
        repeat(100) { callback.onAvailable(ShadowNetwork.newInstance(it + 2)) }
        release.complete(Unit); yield()
        assertEquals(2, count)
        job.cancelAndJoin(); assertTrue(shadow.networkCallbacks.isEmpty()); scope.cancel()
    }
}
