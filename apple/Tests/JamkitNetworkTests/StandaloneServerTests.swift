import Foundation
import JamkitCore
import JamkitNetwork
import JamkitProtocol
import XCTest

final class StandaloneServerTests: XCTestCase, @unchecked Sendable {
    func testRealServerWithGeneratedDevelopmentCA() async throws {
        let environment = ProcessInfo.processInfo.environment
        guard let serverPath = environment["JAMKIT_SWIFT_SERVER"],
            let credentialsPath = environment["JAMKIT_SWIFT_DEVCREDENTIALS"]
        else {
            throw XCTSkip("Run scripts/test-swift.sh to include the standalone server")
        }
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("jamkit-standalone-\(UUID())")
        try FileManager.default.createDirectory(
            at: root, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        defer { try? FileManager.default.removeItem(at: root) }
        let credentials = root.appendingPathComponent("credentials")
        let tokenFile = root.appendingPathComponent("access.token")
        let issue = Process()
        issue.executableURL = URL(fileURLWithPath: credentialsPath)
        issue.arguments = ["-out", credentials.path, "-user", "swift-standalone", "-token-out", tokenFile.path]
        issue.standardOutput = FileHandle.nullDevice
        issue.standardError = FileHandle.nullDevice
        try issue.run()
        issue.waitUntilExit()
        guard issue.terminationStatus == 0 else { throw CocoaError(.executableLoad) }
        let logURL = root.appendingPathComponent("server.log")
        guard FileManager.default.createFile(atPath: logURL.path, contents: nil, attributes: [.posixPermissions: 0o600])
        else {
            throw CocoaError(.fileWriteUnknown)
        }
        let log = try FileHandle(forWritingTo: logURL)
        defer { try? log.close() }
        let server = Process()
        server.executableURL = URL(fileURLWithPath: serverPath)
        server.standardOutput = log
        server.standardError = log
        var serverEnvironment = environment
        serverEnvironment["DATABASE_URL"] = ""
        serverEnvironment["JAMKIT_GRPC_LISTEN"] = "127.0.0.1:0"
        serverEnvironment["JAMKIT_HEALTH_LISTEN"] = "127.0.0.1:0"
        serverEnvironment["JAMKIT_LOG_LEVEL"] = "info"
        serverEnvironment["JAMKIT_TLS_CERT_FILE"] = credentials.appendingPathComponent("tls-server.pem").path
        serverEnvironment["JAMKIT_TLS_KEY_FILE"] = credentials.appendingPathComponent("tls-server.key").path
        serverEnvironment["JAMKIT_JWT_PUBLIC_KEY_FILE"] = credentials.appendingPathComponent("jwt-public.pem").path
        serverEnvironment["JAMKIT_JWT_ISSUER"] = "appljamkit"
        serverEnvironment["JAMKIT_JWT_AUDIENCE"] = "jamkit-client"
        server.environment = serverEnvironment
        try server.run()
        defer {
            if server.isRunning {
                server.terminate()
                server.waitUntilExit()
            }
        }
        let deadline = ContinuousClock.now.advanced(by: .seconds(10))
        var endpoint: ServerEndpoint?
        while endpoint == nil {
            guard server.isRunning, ContinuousClock.now < deadline else { throw CocoaError(.executableLoad) }
            let text = try String(contentsOf: logURL, encoding: .utf8)
            for line in text.split(separator: "\n") {
                guard let data = line.data(using: .utf8),
                    let record = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                    record["msg"] as? String == "server listening", let address = record["grpc"] as? String,
                    let port = Int(address.split(separator: ":").last ?? "")
                else { continue }
                endpoint = try ServerEndpoint(host: "127.0.0.1", port: port)
            }
            if endpoint == nil { try await Task.sleep(for: .milliseconds(10)) }
        }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(
            String(contentsOf: tokenFile, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines))
        let certificate = try TrustedServerCertificate(
            pemBytes: Array(Data(contentsOf: credentials.appendingPathComponent("tls-ca.pem"))))
        try await withJamRPCClient(endpoint: XCTUnwrap(endpoint), tokens: tokens, certificate: certificate) { client in
            let identity = try await client.getIdentity()
            XCTAssertEqual(identity.participantID, "swift-standalone")
            var request = Appljamkit_V1_CreateRoomRequest()
            request.name = "Standalone Swift Jam"
            let created = try await client.createRoom(request)
            let room = try await client.connect(
                requestProducer: { writer in
                    var hello = Appljamkit_V1_ClientEvent()
                    hello.hello.roomID = created.roomID
                    hello.hello.participantID = identity.participantID
                    hello.hello.useElapsedTime = true
                    try await writer.write(hello)
                    try await Task.sleep(for: .seconds(60))
                },
                onResponse: { response in
                    var replica = RoomReplica(roomID: created.roomID)
                    for try await event in response.messages {
                        try replica.apply(event)
                        if !replica.recovering { return try XCTUnwrap(replica.room) }
                    }
                    throw RoomProtocolError.invalidRecovery
                })
            XCTAssertEqual(room.name, "Standalone Swift Jam")
            XCTAssertEqual(room.hostID, "swift-standalone")
        }
        await tokens.clear()
    }
}
