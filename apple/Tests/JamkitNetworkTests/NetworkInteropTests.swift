import Foundation
import GRPCCore
import JamkitCore
import JamkitProtocol
import XCTest

@testable import JamkitNetwork

final class NetworkFixture: @unchecked Sendable {
    let process: Process
    let directory: URL
    let endpoint: ServerEndpoint
    let certificate: TrustedServerCertificate
    let certificateBytes: [UInt8]
    let token: String
    let guestToken: String

    init(arguments: [String] = []) throws {
        guard let executable = ProcessInfo.processInfo.environment["JAMKIT_SWIFT_NETWORK_FIXTURE"] else {
            throw XCTSkip("Run scripts/test-swift.sh to include real Go TLS interoperability")
        }
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent("jamkit-swift-\(UUID())")
        try FileManager.default.createDirectory(
            at: directory, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        let process = Process()
        process.executableURL = URL(fileURLWithPath: executable)
        process.arguments = ["-directory", directory.path] + arguments
        process.standardOutput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        do {
            try process.run()
            let ready = directory.appendingPathComponent("ready.properties")
            let deadline = Date().addingTimeInterval(10)
            while !FileManager.default.fileExists(atPath: ready.path) {
                guard process.isRunning, Date() < deadline else { throw CocoaError(.executableLoad) }
                Thread.sleep(forTimeInterval: 0.01)
            }
            let entries = try String(contentsOf: ready, encoding: .utf8).split(separator: "\n").map {
                $0.split(separator: "=", maxSplits: 1).map(String.init)
            }
            let properties = Dictionary(uniqueKeysWithValues: entries.map { ($0[0], $0[1]) })
            endpoint = try ServerEndpoint(host: "127.0.0.1", port: XCTUnwrap(Int(XCTUnwrap(properties["port"]))))
            token = try XCTUnwrap(properties["token"])
            guestToken = try XCTUnwrap(properties["guest_token"])
            certificateBytes = Array(try Data(contentsOf: directory.appendingPathComponent("ca.crt")))
            certificate = try TrustedServerCertificate(pemBytes: certificateBytes)
        } catch {
            if process.isRunning {
                process.terminate()
                process.waitUntilExit()
            }
            try? FileManager.default.removeItem(at: directory)
            throw error
        }
        self.process = process
        self.directory = directory
    }

    func close() {
        if process.isRunning {
            process.terminate()
            process.waitUntilExit()
        }
        try? FileManager.default.removeItem(at: directory)
    }
}

final class NetworkInteropTests: XCTestCase, @unchecked Sendable {
    private struct BrokenTokens: AccessTokenSource {
        func currentToken() async throws -> String? {
            throw NSError(domain: "private-source-diagnostic", code: 1)
        }
    }

    func testDNSHostnameWorksWithSelectedCA() async throws {
        let f = try NetworkFixture()
        defer { f.close() }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(f.token)
        let endpoint = try ServerEndpoint(host: "LOCALHOST", port: f.endpoint.port)
        try await withJamRPCClient(endpoint: endpoint, tokens: tokens, certificate: f.certificate) { client in
            let identity = try await client.getIdentity()
            XCTAssertEqual(identity.participantID, "kotlin-host")
        }
    }

    func testTokenSourceFailureIsRedacted() async throws {
        let f = try NetworkFixture()
        defer { f.close() }
        do {
            try await withJamRPCClient(endpoint: f.endpoint, tokens: BrokenTokens(), certificate: f.certificate) {
                _ = try await $0.getIdentity()
            }
            XCTFail("Failed credential source accepted")
        } catch let error as RPCError {
            XCTAssertEqual(error.code, .unauthenticated)
            XCTAssertNil(error.cause)
            XCTAssertFalse(String(describing: error).contains("private-source-diagnostic"))
        }
    }

    private func expect(_ code: RPCError.Code, operation: @Sendable () async throws -> Void) async {
        do {
            try await operation()
            XCTFail("RPC unexpectedly succeeded")
        } catch let error as RPCError { XCTAssertEqual(error.code, code) } catch {
            XCTFail("Unexpected error type: \(type(of: error))")
        }
    }

    func testGoIdentityRoomStreamConfirmationAndCredentialRotation() async throws {
        let f = try NetworkFixture()
        defer { f.close() }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(f.token)
        try await withJamRPCClient(endpoint: f.endpoint, tokens: tokens, certificate: f.certificate) { client in
            let identity = try await client.getIdentity()
            XCTAssertEqual(identity.participantID, "kotlin-host")
            var create = Appljamkit_V1_CreateRoomRequest()
            create.name = "Swift TLS Jam"
            create.collaborativePlayback = true
            let created = try await client.createRoom(create)
            let (outgoing, continuation) = AsyncStream<Appljamkit_V1_ClientEvent>.makeStream(
                bufferingPolicy: .bufferingOldest(1))
            defer { continuation.finish() }
            let state = try await client.connect(
                requestProducer: { writer in
                    var hello = Appljamkit_V1_ClientEvent()
                    hello.hello.roomID = created.roomID
                    hello.hello.participantID = identity.participantID
                    hello.hello.useElapsedTime = true
                    hello.hello.commandResults = true
                    try await writer.write(hello)
                    for await event in outgoing { try await writer.write(event) }
                },
                onResponse: { response in
                    var replica = RoomReplica(roomID: created.roomID)
                    var confirmed = false
                    for try await event in response.messages {
                        try replica.apply(event)
                        if case .recoveryComplete? = event.payload {
                            var command = Appljamkit_V1_ClientEvent()
                            command.requestID = "swift-add"
                            command.queue.action = .add
                            command.queue.item.id = "swift-q"
                            command.queue.item.provider = "demo"
                            command.queue.item.trackID = "demo:swift"
                            command.queue.item.durationMillis = 30_000
                            continuation.yield(try replica.stamp(command))
                        }
                        if case .commandAccepted(let accepted)? = event.payload {
                            confirmed = accepted.requestID == "swift-add"
                        }
                        if confirmed, replica.room?.queue.items.count == 1 { return try XCTUnwrap(replica.room) }
                    }
                    throw RoomProtocolError.invalidRecovery
                })
            XCTAssertEqual(state.name, "Swift TLS Jam")
            XCTAssertEqual(state.queue.items.first?.id, "swift-q")
            await self.expect(.failedPrecondition) { _ = try await client.getAccount() }
            try await tokens.replace("invalid.valid.token")
            await self.expect(.unauthenticated) { _ = try await client.getIdentity() }
            try await tokens.replace(f.guestToken)
            let guest = try await client.getIdentity()
            XCTAssertEqual(guest.participantID, "kotlin-guest")
            var get = Appljamkit_V1_GetRoomStateRequest()
            get.roomID = created.roomID
            let request = get
            await self.expect(.permissionDenied) { _ = try await client.getRoomState(request) }
            var join = Appljamkit_V1_JoinRoomRequest()
            join.inviteCode = created.inviteCode
            let joined = try await client.joinRoom(join)
            XCTAssertEqual(joined.roomID, created.roomID)
            let current = try await client.connect(
                requestProducer: { writer in
                    var hello = Appljamkit_V1_ClientEvent()
                    hello.hello.roomID = created.roomID
                    hello.hello.participantID = "kotlin-guest"
                    hello.hello.useElapsedTime = true
                    try await writer.write(hello)
                    try await Task.sleep(for: .seconds(60))
                },
                onResponse: { response in
                    for try await event in response.messages {
                        if case .recoveryComplete? = event.payload { return try await client.getRoomState(request) }
                    }
                    throw RoomProtocolError.invalidRecovery
                })
            XCTAssertEqual(current.queue.items.count, 1)
            await tokens.clear()
            await self.expect(.unauthenticated) { _ = try await client.getIdentity() }
        }
    }

    func testSystemRootsRejectSelfSignedFixture() async throws {
        let f = try NetworkFixture()
        defer { f.close() }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(f.token)
        await expect(.unavailable) {
            try await withJamRPCClient(endpoint: f.endpoint, tokens: tokens) { _ = try await $0.getIdentity() }
        }
    }

    func testSelectedCertificateStillChecksPeerHostname() async throws {
        let f = try NetworkFixture(arguments: ["-certificate-host", "wrong.invalid"])
        defer { f.close() }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(f.token)
        await expect(.unavailable) {
            try await withJamRPCClient(endpoint: f.endpoint, tokens: tokens, certificate: f.certificate) {
                _ = try await $0.getIdentity()
            }
        }
    }

    func testTLS12IsRejected() async throws {
        let f = try NetworkFixture(arguments: ["-tls-version", "1.2"])
        defer { f.close() }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(f.token)
        await expect(.unavailable) {
            try await withJamRPCClient(endpoint: f.endpoint, tokens: tokens, certificate: f.certificate) {
                _ = try await $0.getIdentity()
            }
        }
    }

    func testUnaryDeadlineAndMessageBounds() async throws {
        let f = try NetworkFixture(arguments: ["-identity-delay", "500ms"])
        defer { f.close() }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(f.token)
        try await withJamRPCClient(
            endpoint: f.endpoint, tokens: tokens, certificate: f.certificate, unaryTimeout: .milliseconds(100)
        ) { client in
            // waitForReady is false: a cold connection can return Unavailable
            // before the RPC deadline. Establish this fixture's connection first.
            // The server rejects an empty name before creating any room.
            let warmupDeadline = ContinuousClock.now.advanced(by: .seconds(5))
            var warmed = false
            while ContinuousClock.now < warmupDeadline {
                do {
                    _ = try await client.createRoom(Appljamkit_V1_CreateRoomRequest())
                    XCTFail("Fixture accepted an invalid warmup request")
                    return
                } catch let error as RPCError where error.code == .invalidArgument {
                    warmed = true
                    break
                } catch let error as RPCError
                    where error.code == .unavailable || error.code == .deadlineExceeded
                {
                    try await Task.sleep(for: .milliseconds(100))
                }
            }
            XCTAssertTrue(warmed, "Fixture connection did not become ready")
            guard warmed else { return }
            let started = ContinuousClock.now
            do {
                _ = try await client.getIdentity()
                XCTFail("Delayed identity escaped its RPC deadline")
            } catch let error as RPCError {
                let elapsed = started.duration(to: .now)
                XCTAssertGreaterThanOrEqual(elapsed, .milliseconds(90))
                XCTAssertLessThan(elapsed, .seconds(3))
                // The pinned NIO transport maps an HTTP/2 CANCEL reset to
                // Unavailable. The server's grpc-timeout and the client's local
                // deadline can race. Accept only that specific reset after the
                // timeout budget; other Unavailable errors must still fail.
                let canceledReset =
                    error.code == .unavailable
                    && error.message == "Stream unexpectedly closed: received RST_STREAM frame (0x8: cancel)."
                XCTAssertTrue(error.code == .deadlineExceeded || canceledReset, "Unexpected deadline error: \(error)")
            }
            var create = Appljamkit_V1_CreateRoomRequest()
            create.name = String(repeating: "x", count: 70_000)
            let request = create
            await self.expect(.resourceExhausted) { _ = try await client.createRoom(request) }
        }
        let large = try NetworkFixture(arguments: ["-identity-bytes", "70000"])
        defer { large.close() }
        try await tokens.replace(large.token)
        try await withJamRPCClient(endpoint: large.endpoint, tokens: tokens, certificate: large.certificate) { client in
            // The pinned transport rejects the frame before deserialization and
            // maps that stream failure to Internal. It must not return payloads.
            await self.expect(.internalError) { _ = try await client.getIdentity() }
        }
    }

    func testScopeExitStopsRetainedClientAndRejectsCertificateBundles() async throws {
        let f = try NetworkFixture()
        defer { f.close() }
        XCTAssertThrowsError(try TrustedServerCertificate(pemBytes: f.certificateBytes + f.certificateBytes))
        let tokens = MemoryAccessTokens()
        try await tokens.replace(f.token)
        let retained = try await withJamRPCClient(endpoint: f.endpoint, tokens: tokens, certificate: f.certificate) {
            client in
            _ = try await client.getIdentity()
            return client
        }
        do {
            _ = try await retained.getIdentity()
            XCTFail("Stopped client accepted a call")
        } catch {}
    }

    func testCallerCancellationStopsLiveStream() async throws {
        let f = try NetworkFixture()
        defer { f.close() }
        let tokens = MemoryAccessTokens()
        try await tokens.replace(f.token)
        let (ready, continuation) = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))
        defer { continuation.finish() }
        let task = Task {
            defer { continuation.finish() }
            try await withJamRPCClient(endpoint: f.endpoint, tokens: tokens, certificate: f.certificate) { client in
                var create = Appljamkit_V1_CreateRoomRequest()
                create.name = "Cancellation"
                let created = try await client.createRoom(create)
                try await client.connect(
                    requestProducer: { writer in
                        var hello = Appljamkit_V1_ClientEvent()
                        hello.hello.roomID = created.roomID
                        hello.hello.participantID = "kotlin-host"
                        hello.hello.useElapsedTime = true
                        try await writer.write(hello)
                        try await Task.sleep(for: .seconds(60))
                    },
                    onResponse: { response in
                        for try await event in response.messages {
                            if case .recoveryComplete? = event.payload { continuation.yield(()) }
                        }
                    })
            }
        }
        var iterator = ready.makeAsyncIterator()
        guard await iterator.next() != nil else {
            try await task.value
            XCTFail("Stream ended before recovery")
            return
        }
        let canceled = ContinuousClock.now
        task.cancel()
        do {
            try await task.value
            XCTFail("Canceled stream succeeded")
        } catch {}
        XCTAssertLessThan(canceled.duration(to: .now), .seconds(5))
    }
}
