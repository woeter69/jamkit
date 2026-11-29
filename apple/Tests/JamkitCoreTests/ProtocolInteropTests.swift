import Foundation
import GRPCCore
import JamkitCore
import JamkitProtocol
import SwiftProtobuf
import XCTest

final class ProtocolInteropTests: XCTestCase {
    func testGeneratedServiceDescriptorsMatchWireMethods() {
        XCTAssertEqual(Appljamkit_V1_JamService.descriptor.fullyQualifiedService, "appljamkit.v1.JamService")
        XCTAssertEqual(
            Appljamkit_V1_JamService.Method.GetIdentity.descriptor.fullyQualifiedMethod,
            "appljamkit.v1.JamService/GetIdentity")
        XCTAssertEqual(Appljamkit_V1_JamService.Method.GetIdentity.descriptor.type, .unary)
        XCTAssertEqual(Appljamkit_V1_JamService.Method.Connect.descriptor.type, .bidirectionalStreaming)
        XCTAssertEqual(
            Appljamkit_V1_LibraryService.Method.OpenSavedRoom.descriptor.fullyQualifiedMethod,
            "appljamkit.v1.LibraryService/OpenSavedRoom")
    }

    private func fixture(_ request: [String: String]) throws -> [String: String] {
        guard let path = ProcessInfo.processInfo.environment["JAMKIT_SWIFT_FIXTURE"], !path.isEmpty else {
            throw XCTSkip("Run scripts/test-swift.sh to include Go binary-contract interoperability")
        }
        let process = Process()
        process.executableURL = URL(fileURLWithPath: path)
        let input = Pipe()
        let output = Pipe()
        let errors = Pipe()
        process.standardInput = input
        process.standardOutput = output
        process.standardError = errors
        try process.run()
        try input.fileHandleForWriting.write(contentsOf: JSONEncoder().encode(request))
        try input.fileHandleForWriting.close()
        let data = output.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        guard process.terminationStatus == 0 else {
            XCTFail(
                "Go fixture failed: \(String(decoding: errors.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self))"
            )
            throw CocoaError(.executableRuntimeMismatch)
        }
        return try JSONDecoder().decode([String: String].self, from: data)
    }

    private func roundTrip<M: SwiftProtobuf.Message>(_ value: M, kind: String) throws -> M {
        let bytes: [UInt8] = try value.serializedBytes()
        let response = try fixture(["operation": "roundtrip", "kind": kind, "data": Data(bytes).base64EncodedString()])
        let encoded = try XCTUnwrap(response["data"])
        let data = try XCTUnwrap(Data(base64Encoded: encoded))
        return try M(serializedBytes: data)
    }

    func testGoSnapshotRecoveryAndUnsignedValues() throws {
        let messages = try fixture(["operation": "fixture"])
        let snapshotData = try XCTUnwrap(Data(base64Encoded: XCTUnwrap(messages["server"])))
        let event = try RoomEventDecoder.decode(Array(snapshotData))
        XCTAssertEqual(event.sequence, UInt64.max - 1)
        XCTAssertEqual(event.stateVersion, UInt64.max)
        XCTAssertEqual(event.serverElapsedNanos, Int64.max)
        XCTAssertEqual(event.snapshot.name, "Café / Jam 🎵")
        XCTAssertEqual(event.snapshot.playback.generation, UInt64.max)
        XCTAssertEqual(event.snapshot.queue.items.first?.votes, 2)
        var replica = RoomReplica(roomID: "go-room")
        try replica.apply(event)
        let boundaryData = try XCTUnwrap(Data(base64Encoded: XCTUnwrap(messages["boundary"])))
        try replica.apply(RoomEventDecoder.decode(Array(boundaryData)))
        XCTAssertFalse(replica.recovering)
        let stamped = try replica.stamp(.init())
        XCTAssertEqual(stamped.expectedStateVersion, UInt64.max)
        XCTAssertEqual(stamped.clockID, "go-clock")
        // Includes the unknown field appended by the Go encoder. Equality
        // covers its retention across Swift -> Go -> Swift serialization.
        XCTAssertEqual(try roundTrip(event, kind: "server"), event)
    }

    func testGoClientIdentityAndLibraryMessages() throws {
        let messages = try fixture(["operation": "fixture"])
        let clientData = try XCTUnwrap(Data(base64Encoded: XCTUnwrap(messages["client"])))
        let client = try Appljamkit_V1_ClientEvent(serializedBytes: clientData)
        XCTAssertEqual(client.clockProbe.probeID, UInt64.max)
        XCTAssertEqual(client.clockProbe.clientSendElapsedNanos, Int64.max)
        XCTAssertEqual(try roundTrip(client, kind: "client"), client)
        let identityData = try XCTUnwrap(Data(base64Encoded: XCTUnwrap(messages["identity"])))
        let identity = try Appljamkit_V1_GetIdentityResponse(serializedBytes: identityData)
        XCTAssertEqual(identity.participantID, "go-host")
        XCTAssertEqual(identity.tokenExpiresUnixMillis, Int64.max)
        XCTAssertEqual(try roundTrip(identity, kind: "identity"), identity)
        let libraryData = try XCTUnwrap(Data(base64Encoded: XCTUnwrap(messages["library"])))
        let library = try Appljamkit_V1_GetAccountResponse(serializedBytes: libraryData)
        XCTAssertEqual(library.account.preferencesRevision, UInt64.max)
        XCTAssertEqual(library.account.preferences.theme, .dark)
        XCTAssertEqual(try roundTrip(library, kind: "library"), library)
    }

    func testSwiftCommandsSurviveGoDecoding() throws {
        var event = Appljamkit_V1_ClientEvent()
        event.clockID = "swift-clock"
        event.roomSessionID = "swift-session"
        event.requestID = "swift-request"
        event.expectedStateVersion = UInt64.max
        event.queue.action = .add
        event.queue.item.id = "swift-q"
        event.queue.item.trackID = "demo:swift"
        event.queue.item.durationMillis = 30_000
        event.queue.item.provider = "demo"
        XCTAssertEqual(try roundTrip(event, kind: "client"), event)
    }
}
