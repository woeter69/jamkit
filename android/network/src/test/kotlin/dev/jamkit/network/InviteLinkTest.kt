package dev.jamkit.network

import org.junit.Assert.*
import org.junit.Test

class InviteLinkTest {
    @Test fun roundTripsDnsIpv4Ipv6AndCanonicalizesInternationalHost() {
        for (host in listOf("EXAMPLE.org", "127.0.0.1", "::1", "2001:db8::4", "bücher.example")) {
            val expected = InviteLink.create(ServerEndpoint(host, 7443), "a1B2_-code")
            val actual = InviteLink.parse(expected.encode())!!
            assertEquals(expected.endpoint.toString(), actual.endpoint.toString())
            assertEquals(expected.code, actual.code)
            assertEquals(expected.encode(), actual.encode())
        }
    }
    @Test fun sharesCanonicalServerWithoutAllowingUserInfoResolversOrPaths() {
        for (server in listOf("localhost:7443", "127.0.0.1:443", "[::1]:7443")) {
            assertEquals(server, InviteLink.forServer(server, "abc")!!.endpoint.toString())
        }
        for (server in listOf("localhost", "https://localhost:443", "user@localhost:443", "localhost:443/path", "localhost:443?token=x", "localhost:443#fragment", "localhost:0"))
            assertNull(server, InviteLink.forServer(server, "abc"))
    }
    @Test fun rejectsMissingRepeatedUnknownAndCredentialParameters() {
        val root = "jamkit://join/abc?"
        for (query in listOf("", "host=x", "port=443", "host=x&host=y", "port=443&port=443", "host=x&port=443&token=secret", "host=x&token=secret", "host=x&port=443=secret", "host=x&port="))
            assertNull(query, InviteLink.parse(root + query))
    }
    @Test fun rejectsSpoofedSchemesAuthoritiesAndNonCanonicalPaths() {
        for (root in listOf("https://join/abc", "jamkit://evil/abc", "jamkit://user@join/abc", "jamkit://join:443/abc", "jamkit://join/", "jamkit://join/abc/extra", "jamkit://join/%61bc", "jamkit:join/abc"))
            assertNull(root, InviteLink.parse("$root?host=localhost&port=7443"))
    }
    @Test fun rejectsFragmentControlsOversizeAndInvalidEncoding() {
        val valid = "jamkit://join/abc?host=localhost&port=7443"
        for (value in listOf("$valid#ignored", " $valid", "$valid\n", valid.replace("localhost", "%00localhost"), valid.replace("localhost", "%ZZ"), "x".repeat(1025)))
            assertNull(InviteLink.parse(value))
        assertNull(InviteLink.parse("jamkit://join/${"a".repeat(129)}?host=localhost&port=7443"))
    }
    @Test fun rejectsInvalidEndpointAndPortForms() {
        for (endpoint in listOf("host=http%3A%2F%2Fx&port=443", "host=evil%40host&port=443", "host=%252e&port=443", "host=localhost&port=0", "host=localhost&port=65536", "host=localhost&port=0443", "host=localhost&port=-1", "host=&port=443"))
            assertNull(endpoint, InviteLink.parse("jamkit://join/abc?$endpoint"))
    }
    @Test fun invitationStringRepresentationRedactsAdmissionCode() {
        val link = InviteLink.create(ServerEndpoint("localhost", 7443), "secret-invite")
        assertFalse(link.toString().contains("secret-invite"))
        assertTrue(link.toString().contains("localhost:7443"))
    }
}
