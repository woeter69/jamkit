@file:OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
package dev.jamkit.android.audio

import android.content.Context
import android.content.ContextWrapper
import android.net.ConnectivityManager
import android.os.SystemClock
import androidx.test.core.app.ApplicationProvider
import dev.jamkit.network.*
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowNetwork

/** Native binding/resource lifecycle with a silent provider and a cancellable test stream. */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [26, 35])
class AndroidJamPlaybackHostTest {
    private class Provider : AudioProvider {
        override val state = MutableStateFlow(PlaybackSnapshot())
        override val capabilities = ProviderCapabilities(true, true)
        override fun search(query: String) = DemoCatalog.search(query)
        override fun resolve(id: String) = DemoCatalog.find(id)
        override suspend fun prepare(id: String) { error("No media is requested by this test") }
        override fun playAt(elapsedRealtimeNanos: Long, positionMillis: Long) { error("No audio is played") }
        override fun pause() {}
        override fun seek(positionMillis: Long) {}
        override fun close() {}
    }
    private fun session() = RoomSession(RoomStream { flow { awaitCancellation() } }, "room", "host", nowNanos = SystemClock::elapsedRealtimeNanos)
    @Test fun runningBindingOwnsRegistrationAndCloseUnregistersAndFencesLateCallbacks() = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        val context = ApplicationProvider.getApplicationContext<Context>()
        val shadow = shadowOf(context.getSystemService(ConnectivityManager::class.java))
        shadow.setNetworkCallbacksEnabled(false); shadow.setStrictUnregistration(true)
        val binding = AndroidJamPlayback(session(), Provider(), context)
        val job = backgroundScope.launch { binding.run() }
        try {
            runCurrent()
            val callback = shadow.networkCallbacks.single()
            withContext(Dispatchers.Default) { withTimeout(5_000) { binding.session.state.first { it.connection == RoomConnection.Recovering } } }
            val before = binding.session.state.value.clockRevision
            callback.onAvailable(ShadowNetwork.newInstance(42)); runCurrent()
            withContext(Dispatchers.Default) { withTimeout(5_000) { binding.session.state.first { it.clockRevision > before } } }
            binding.close(); job.cancelAndJoin()
            assertTrue(shadow.networkCallbacks.isEmpty())
            val revision = binding.session.state.value.clockRevision
            callback.onAvailable(ShadowNetwork.newInstance(43)); runCurrent()
            assertEquals(revision, binding.session.state.value.clockRevision)
        } finally {
            withContext(NonCancellable) { binding.close(); job.cancelAndJoin() }
            Dispatchers.resetMain()
        }
    }
    @Test fun missingConnectivityServiceDoesNotTerminateRoomSession() = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        val base = ApplicationProvider.getApplicationContext<Context>()
        val context = object : ContextWrapper(base) {
            override fun getApplicationContext(): Context = this
            override fun getSystemService(name: String): Any? = if (name == Context.CONNECTIVITY_SERVICE) null else super.getSystemService(name)
        }
        val binding = AndroidJamPlayback(session(), Provider(), context)
        val job = backgroundScope.launch { binding.run() }
        try {
            runCurrent()
            withContext(Dispatchers.Default) { withTimeout(5_000) { binding.session.state.first { it.connection == RoomConnection.Recovering } } }
            assertTrue(job.isActive)
            assertTrue(org.robolectric.shadows.ShadowLog.getLogsForTag("Jamkit").any { it.msg.startsWith("Default network monitoring unavailable") })
            assertTrue(shadowOf(base.getSystemService(ConnectivityManager::class.java)).networkCallbacks.isEmpty())
        } finally {
            withContext(NonCancellable) { binding.close(); job.cancelAndJoin() }
            Dispatchers.resetMain()
        }
    }
    @Test fun closeBeforeRunDoesNotRegisterPlatformCallback() = runTest {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val binding = AndroidJamPlayback(session(), Provider(), context)
        binding.close(); binding.run()
        assertTrue(shadowOf(context.getSystemService(ConnectivityManager::class.java)).networkCallbacks.isEmpty())
    }

    @Test fun nativeBindingStaysRegisteredWhileParkedAndExplicitRetryUsesSameSession() = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        val context = ApplicationProvider.getApplicationContext<Context>()
        val shadow = shadowOf(context.getSystemService(ConnectivityManager::class.java)); shadow.setNetworkCallbacksEnabled(false)
        val attempts = java.util.concurrent.atomic.AtomicInteger()
        val session = RoomSession(RoomStream { flow {
            if (attempts.incrementAndGet() == 1) throw io.grpc.Status.UNAVAILABLE.asException()
            awaitCancellation()
        } }, "room", "host", config = RoomSessionConfig(maxReconnects = 0, clockSampling = false), nowNanos = SystemClock::elapsedRealtimeNanos)
        val binding = AndroidJamPlayback(session, Provider(), context)
        val job = backgroundScope.launch { binding.run() }
        try {
            runCurrent()
            withContext(Dispatchers.Default) { withTimeout(5_000) { session.state.first { it.connection == RoomConnection.WaitingForRetry } } }
            assertTrue(job.isActive); assertEquals(1, shadow.networkCallbacks.size)
            assertTrue(binding.retryConnection()); assertFalse(binding.retryConnection())
            withContext(Dispatchers.Default) { withTimeout(5_000) { session.state.first { it.connection == RoomConnection.Recovering } } }
            assertEquals(2, attempts.get()); assertEquals(1L, session.state.value.retryRounds)
            assertSame(session, binding.session); assertEquals(1, shadow.networkCallbacks.size)
        } finally {
            withContext(NonCancellable) { binding.close(); job.cancelAndJoin() }
            assertTrue(shadow.networkCallbacks.isEmpty())
            Dispatchers.resetMain()
        }
    }

}
