import GRPCCore
import JamkitProtocol
import XCTest

@testable import JamkitNetwork

final class ConfigurationTests: XCTestCase, @unchecked Sendable {
    func testCodecsRejectOversizedMessages() {
        var request = Appljamkit_V1_CreateRoomRequest()
        request.name = String(repeating: "x", count: 70000)
        XCTAssertThrowsError(
            try BoundedProtobufSerializer<Appljamkit_V1_CreateRoomRequest>().serialize(request) as [UInt8]
        ) {
            XCTAssertEqual(($0 as? RPCError)?.code, .resourceExhausted)
        }
        XCTAssertThrowsError(
            try BoundedProtobufDeserializer<Appljamkit_V1_GetIdentityResponse>().deserialize(
                Array(repeating: UInt8(0), count: 65537))
        ) {
            XCTAssertEqual(($0 as? RPCError)?.code, .resourceExhausted)
        }
    }
    func testEndpointValidation() throws {
        XCTAssertEqual(try ServerEndpoint(host: "EXAMPLE.com").host, "example.com")
        XCTAssertEqual(try ServerEndpoint(host: "::1", port: 7443).description, "[::1]:7443")
        XCTAssertEqual(try ServerEndpoint(host: "127.0.0.1").description, "127.0.0.1:443")
        for host in [
            "", " host", "host ", "https://host", "user@host", "host/path", "[::1]", "fe80::1%lo", ":::1", "-host",
            "host-", "host..com", "host.", "localhost:7443", "999.1.1.1", "é.test",
            String(repeating: "a", count: 64) + ".test",
        ] {
            XCTAssertThrowsError(try ServerEndpoint(host: host))
        }
        for port in [0, -1, 65536] { XCTAssertThrowsError(try ServerEndpoint(host: "localhost", port: port)) }
    }

    func testTLSVersionVerificationAndCertificateValidation() {
        let tls = tlsConfiguration(certificate: nil)
        XCTAssertEqual(tls.minimumTLSVersion, .tlsv13)
        XCTAssertEqual(tls.maximumTLSVersion, .tlsv13)
        XCTAssertEqual(tls.certificateVerification, .fullVerification)
        XCTAssertEqual(tls.applicationProtocols, ["h2"])
        for bytes in [[], Array("not a certificate".utf8), Array(repeating: UInt8(65), count: 65537)] {
            XCTAssertThrowsError(try TrustedServerCertificate(pemBytes: bytes))
        }
    }

    func testMemoryTokenReplacementAndClearing() async throws {
        let tokens = MemoryAccessTokens()
        try await tokens.replace("old.valid.token")
        do {
            try await tokens.replace("secret\r\nvalue")
            XCTFail("Invalid token accepted")
        } catch {}
        let old = await tokens.currentToken()
        XCTAssertEqual(old, "old.valid.token")
        try await tokens.replace("new.valid.token")
        let new = await tokens.currentToken()
        XCTAssertEqual(new, "new.valid.token")
        await tokens.clear()
        let cleared = await tokens.currentToken()
        XCTAssertNil(cleared)
    }

    func testTimeoutConfigurationRejectsUnboundedValues() async throws {
        for timeout in [Duration.zero, .seconds(-1), .seconds(11)] {
            do {
                try await withJamRPCClient(
                    endpoint: ServerEndpoint(host: "localhost"), tokens: MemoryAccessTokens(), unaryTimeout: timeout
                ) { _ in XCTFail("Invalid timeout entered scope") }
                XCTFail("Invalid timeout accepted")
            } catch { XCTAssertEqual(error as? ConnectionConfigurationError, .invalidTimeout) }
        }
    }
}
