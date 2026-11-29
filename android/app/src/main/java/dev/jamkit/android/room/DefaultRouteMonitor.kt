package dev.jamkit.android.room

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.os.Handler
import android.os.Looper
import android.os.Parcel
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.buffer
import kotlinx.coroutines.flow.callbackFlow

private fun snapshot(properties: LinkProperties): LinkProperties {
    val parcel = Parcel.obtain()
    return try {
        properties.writeToParcel(parcel, 0)
        parcel.setDataPosition(0)
        LinkProperties.CREATOR.createFromParcel(parcel)
    } finally { parcel.recycle() }
}

/** Route hints, not Internet validation. LAN/loopback room reachability remains a transport decision. */
internal fun defaultRouteChanges(context: Context): Flow<Unit> = callbackFlow {
    val manager = context.applicationContext.getSystemService(ConnectivityManager::class.java)
        ?: error("Connectivity service unavailable")
    val active = AtomicBoolean(true)
    // Android serializes these callbacks onto the supplied main handler.
    var current: Network? = null
    var properties: LinkProperties? = null
    val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            if (active.get() && current != network) {
                current = network; properties = null; trySend(Unit)
            }
        }
        override fun onLost(network: Network) {
            if (active.get() && current == network) {
                current = null; properties = null; trySend(Unit)
            }
        }
        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
            if (active.get() && current == network) {
                val previous = properties
                properties = snapshot(linkProperties)
                if (previous != null && previous != properties) trySend(Unit)
            }
        }
    }
    manager.registerDefaultNetworkCallback(callback, Handler(Looper.getMainLooper()))
    awaitClose {
        active.set(false)
        manager.unregisterNetworkCallback(callback)
    }
}.buffer(Channel.CONFLATED)
