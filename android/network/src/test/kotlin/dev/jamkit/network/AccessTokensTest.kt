package dev.jamkit.network

import io.grpc.*
import java.util.concurrent.Executor
import org.junit.Assert.*
import org.junit.Test

class AccessTokensTest {
    @Test fun credentialsAreReplacedClearedAndRedacted() {
        val tokens = MemoryAccessTokens()
        tokens.replace("first.token")
        assertEquals("first.token", tokens.currentToken())
        assertFalse(tokens.toString().contains("first.token"))
        tokens.replace("second.token")
        assertEquals("second.token", tokens.currentToken())
        tokens.clear()
        assertNull(tokens.currentToken())
    }
    @Test fun rejectsWhitespaceControlsAndExcessiveTokens() {
        listOf("", "Bearer token", "token\r\nheader", "é", "a".repeat(4097)).forEach { token ->
            assertThrows(IllegalArgumentException::class.java) { MemoryAccessTokens().replace(token) }
        }
    }
    @Test fun unencryptedTransportCannotReadOrTransmitCredentials() {
        var reads = 0
        val result = apply(BearerCredentials { reads++; "secret" }, SecurityLevel.NONE)
        assertEquals(0, reads)
        assertEquals(Status.Code.UNAUTHENTICATED, result.error?.code)
        assertNull(result.headers)
    }
    @Test fun encryptedCallsReadTheCurrentCredentialAndFailuresDoNotLeakIt() {
        val tokens = MemoryAccessTokens()
        val credentials = BearerCredentials(tokens)
        assertEquals(Status.Code.UNAUTHENTICATED, apply(credentials).error?.code)
        tokens.replace("one")
        assertEquals("Bearer one", apply(credentials).headers?.get(key))
        tokens.replace("two")
        assertEquals("Bearer two", apply(credentials).headers?.get(key))
        tokens.clear()
        assertNull(apply(credentials).headers)
        val bad = apply(BearerCredentials { throw IllegalStateException("private credential") })
        assertFalse(bad.error.toString().contains("private credential"))
        assertNull(apply(BearerCredentials { "invalid\nsecret" }).headers)
    }
    private class Result : CallCredentials.MetadataApplier() {
        var headers: Metadata? = null
        var error: Status? = null
        override fun apply(headers: Metadata) { this.headers = headers }
        override fun fail(status: Status) { error = status }
    }
    private fun apply(credentials: BearerCredentials, security: SecurityLevel = SecurityLevel.PRIVACY_AND_INTEGRITY): Result {
        val info = object : CallCredentials.RequestInfo() {
            override fun getMethodDescriptor(): MethodDescriptor<*, *> = appljamkit.v1.JamServiceGrpc.getCreateRoomMethod()
            override fun getSecurityLevel() = security
            override fun getAuthority() = "localhost"
            override fun getTransportAttrs() = Attributes.EMPTY
        }
        return Result().also { credentials.applyRequestMetadata(info, Executor { it.run() }, it) }
    }
    private companion object { val key = Metadata.Key.of("authorization", Metadata.ASCII_STRING_MARSHALLER) }
}
