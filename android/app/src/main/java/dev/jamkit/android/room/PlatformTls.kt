package dev.jamkit.android.room

import java.security.Security
import javax.net.ssl.SSLContext
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.conscrypt.Conscrypt

internal class TlsUnavailableException : Exception("TLS 1.3 unavailable")

/** Complete before creating the first gRPC channel. Prefer the maintained platform provider. */
internal object PlatformTls {
    private val mutex = Mutex()
    private var ready = false
    suspend fun prepare() = withContext(Dispatchers.IO) {
        mutex.withLock {
            if (!ready) {
                fun supported(): Boolean = SSLContext.getInstance("TLS").apply { init(null, null, null) }
                    .supportedSSLParameters.protocols.contains("TLSv1.3")
                try {
                    if (!supported()) Security.insertProviderAt(Conscrypt.newProvider(), 1)
                    if (!supported()) throw TlsUnavailableException()
                } catch (_: LinkageError) { throw TlsUnavailableException() }
                ready = true
            }
        }
    }
}
