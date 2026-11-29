package dev.jamkit.network

import io.grpc.CallCredentials
import io.grpc.Metadata
import io.grpc.SecurityLevel
import io.grpc.Status
import java.util.concurrent.Executor
import java.util.concurrent.atomic.AtomicReference

fun interface AccessTokenSource { fun currentToken(): String? }

/** Session-only credentials. Never persisted, printed, or included in a data-class toString. */
class MemoryAccessTokens : AccessTokenSource {
    private val value = AtomicReference<String?>(null)
    fun replace(token: String) {
        require(validToken(token)) { "Invalid access token format" }
        value.set(token)
    }
    fun clear() { value.set(null) }
    override fun currentToken(): String? = value.get()
    override fun toString() = "MemoryAccessTokens(redacted)"
}

internal fun validToken(token: String): Boolean = token.length in 1..4096 &&
    token.all { it in 'A'..'Z' || it in 'a'..'z' || it in '0'..'9' || it in "-._~+/=" }

internal class BearerCredentials(private val source: AccessTokenSource) : CallCredentials() {
    override fun applyRequestMetadata(info: RequestInfo, executor: Executor, applier: MetadataApplier) {
        if (info.securityLevel != SecurityLevel.PRIVACY_AND_INTEGRITY) {
            applier.fail(Status.UNAUTHENTICATED.withDescription("Encrypted transport required"))
            return
        }
        // The source is a nonblocking in-memory read. No credential text is used in errors.
        val token = try { source.currentToken() } catch (_: Exception) { null }
        if (token == null || !validToken(token)) {
            applier.fail(Status.UNAUTHENTICATED.withDescription("Access token required"))
            return
        }
        applier.apply(Metadata().apply { put(authorization, "Bearer $token") })
    }
    private companion object {
        val authorization = Metadata.Key.of("authorization", Metadata.ASCII_STRING_MARSHALLER)
    }
}
