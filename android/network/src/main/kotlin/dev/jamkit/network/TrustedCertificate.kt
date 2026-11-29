package dev.jamkit.network

import java.io.ByteArrayInputStream
import java.security.KeyStore
import java.security.MessageDigest
import java.security.cert.CertificateFactory
import java.security.cert.X509Certificate
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocketFactory
import javax.net.ssl.TrustManagerFactory

/** One explicitly selected public certificate. It never changes the process/system trust store. */
class TrustedCertificate private constructor(private val certificate: X509Certificate) {
    val sha256: String = MessageDigest.getInstance("SHA-256").digest(certificate.encoded)
        .joinToString(":") { "%02X".format(it.toInt() and 255) }
    override fun toString() = "TrustedCertificate(SHA-256=$sha256)"
    internal fun socketFactory(): SSLSocketFactory {
        certificate.checkValidity()
        val keys = KeyStore.getInstance(KeyStore.getDefaultType()).apply { load(null); setCertificateEntry("selected-server", certificate) }
        val managers = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply { init(keys) }
        return SSLContext.getInstance("TLS").apply { init(null, managers.trustManagers, null) }.socketFactory
    }
    companion object {
        const val MAX_BYTES = 16 * 1024
        fun parse(bytes: ByteArray): TrustedCertificate {
            require(bytes.size in 1..MAX_BYTES) { "Certificate must be at most 16 KiB" }
            val input = ByteArrayInputStream(bytes)
            val certificates = CertificateFactory.getInstance("X.509").generateCertificates(input)
            require(certificates.size == 1) { "Select exactly one server certificate or CA certificate" }
            val cert = certificates.single() as X509Certificate
            cert.checkValidity()
            return TrustedCertificate(cert)
        }
    }
}
