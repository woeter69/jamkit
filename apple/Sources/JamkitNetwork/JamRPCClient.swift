import Foundation
import GRPCCore
import GRPCNIOTransportHTTP2Posix
import GRPCProtobuf
import JamkitProtocol
import NIOCore
import NIOSSL
import SwiftProtobuf

public struct TrustedServerCertificate: Sendable, CustomStringConvertible {
    let certificate: NIOSSLCertificate
    public init(pemBytes: [UInt8]) throws {
        guard pemBytes.count <= WireLimits.maximumMessageBytes,
            let text = String(bytes: pemBytes, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines),
            text.hasPrefix("-----BEGIN CERTIFICATE-----"), text.hasSuffix("-----END CERTIFICATE-----")
        else { throw ConnectionConfigurationError.invalidCertificate }
        do {
            let certificates = try NIOSSLCertificate.fromPEMBytes(pemBytes)
            guard certificates.count == 1 else { throw ConnectionConfigurationError.invalidCertificate }
            certificate = certificates[0]
        } catch { throw ConnectionConfigurationError.invalidCertificate }
    }
    public var description: String { "TrustedServerCertificate(public certificate)" }
}

func tlsConfiguration(certificate: TrustedServerCertificate?) -> TLSConfiguration {
    var config = TLSConfiguration.makeClientConfiguration()
    config.minimumTLSVersion = .tlsv13
    config.maximumTLSVersion = .tlsv13
    config.applicationProtocols = ["h2"]
    config.certificateVerification = .fullVerification
    config.trustRoots = certificate.map { .certificates([$0.certificate]) } ?? .default
    return config
}

/// The closure owns the channel lifetime. Exit or cancellation force-closes its
/// connections; no detached connection runner or additional message queue survives.
public func withJamRPCClient<Result: Sendable>(
    endpoint: ServerEndpoint,
    tokens: any AccessTokenSource,
    certificate: TrustedServerCertificate? = nil,
    unaryTimeout: Duration = .seconds(10),
    body: @Sendable (JamRPCClient) async throws -> Result
) async throws -> Result {
    guard unaryTimeout > .zero, unaryTimeout <= .seconds(10) else { throw ConnectionConfigurationError.invalidTimeout }
    let ssl = try NIOSSLContext(configuration: tlsConfiguration(certificate: certificate))
    var configuration = HTTP2ClientTransport.Posix.Config.defaults
    let serverName = endpoint.isIP ? nil : endpoint.host
    // The supported custom-secure hook lets us enforce TLS 1.3. The standard
    // transport TLS factory fixes its minimum at 1.2. NIOSSL performs full DNS
    // or peer-IP certificate verification; no custom verification callback is used.
    configuration.channelDebuggingCallbacks.onCreateTCPConnection = { channel in
        channel.eventLoop.makeCompletedFuture {
            try channel.pipeline.syncOperations.addHandler(
                NIOSSLClientHandler(context: ssl, serverHostname: serverName), position: .first)
        }
    }
    let transport = try HTTP2ClientTransport.Posix(
        target: .dns(host: endpoint.host, port: endpoint.port),
        transportSecurity: .customSecure,
        config: configuration
    )
    return try await withThrowingDiscardingTaskGroup { group in
        let channel = GRPCClient(transport: transport)
        group.addTask {
            do { try await channel.runConnections() } catch { if !Task.isCancelled { throw error } }
        }
        defer { group.cancelAll() }
        return try await body(JamRPCClient(channel: channel, tokens: tokens, unaryTimeout: unaryTimeout))
    }
}

public final class JamRPCClient: Sendable {
    private let channel: GRPCClient<HTTP2ClientTransport.Posix>
    private let tokens: any AccessTokenSource
    private let unaryTimeout: Duration

    init(channel: GRPCClient<HTTP2ClientTransport.Posix>, tokens: any AccessTokenSource, unaryTimeout: Duration) {
        self.channel = channel
        self.tokens = tokens
        self.unaryTimeout = unaryTimeout
    }

    private func authorization() async throws -> Metadata {
        let token: String?
        do { token = try await tokens.currentToken() } catch {
            throw RPCError(code: .unauthenticated, message: "Access token required")
        }
        guard let token, validAccessToken(token) else {
            throw RPCError(code: .unauthenticated, message: "Access token required")
        }
        return ["authorization": "Bearer \(token)"]
    }

    func options(stream: Bool = false) -> CallOptions {
        var options = CallOptions.defaults
        options.timeout = stream ? nil : unaryTimeout
        options.waitForReady = false
        options.maxRequestMessageBytes = WireLimits.maximumMessageBytes
        options.maxResponseMessageBytes = WireLimits.maximumMessageBytes
        options.executionPolicy = nil
        return options
    }

    private func unary<Input: SwiftProtobuf.Message, Output: SwiftProtobuf.Message>(
        _ message: Input, method: MethodDescriptor, output: Output.Type = Output.self
    ) async throws -> Output {
        // Fail before RPC dispatch: a producer serialization failure can be
        // surfaced by the transport as Unavailable rather than its local cause.
        let _: [UInt8] = try BoundedProtobufSerializer<Input>().serialize(message)
        return try await channel.unary(
            request: ClientRequest(message: message, metadata: authorization()), descriptor: method,
            serializer: BoundedProtobufSerializer<Input>(), deserializer: BoundedProtobufDeserializer<Output>(),
            options: options(),
            onResponse: { try $0.message })
    }

    public func getIdentity() async throws -> Appljamkit_V1_GetIdentityResponse {
        try await unary(
            Appljamkit_V1_GetIdentityRequest(), method: Appljamkit_V1_JamService.Method.GetIdentity.descriptor)
    }
    public func createRoom(_ request: Appljamkit_V1_CreateRoomRequest) async throws -> Appljamkit_V1_CreateRoomResponse
    {
        try await unary(request, method: Appljamkit_V1_JamService.Method.CreateRoom.descriptor)
    }
    public func joinRoom(_ request: Appljamkit_V1_JoinRoomRequest) async throws -> Appljamkit_V1_JoinRoomResponse {
        try await unary(request, method: Appljamkit_V1_JamService.Method.JoinRoom.descriptor)
    }
    public func getRoomState(_ request: Appljamkit_V1_GetRoomStateRequest) async throws -> Appljamkit_V1_RoomState {
        try await unary(request, method: Appljamkit_V1_JamService.Method.GetRoomState.descriptor)
    }
    public func getAccount() async throws -> Appljamkit_V1_GetAccountResponse {
        try await unary(
            Appljamkit_V1_GetAccountRequest(), method: Appljamkit_V1_LibraryService.Method.GetAccount.descriptor)
    }
    public func updatePreferences(_ request: Appljamkit_V1_UpdatePreferencesRequest) async throws
        -> Appljamkit_V1_UpdatePreferencesResponse
    {
        try await unary(request, method: Appljamkit_V1_LibraryService.Method.UpdatePreferences.descriptor)
    }
    public func saveRoom(_ request: Appljamkit_V1_SaveRoomRequest) async throws -> Appljamkit_V1_SaveRoomResponse {
        try await unary(request, method: Appljamkit_V1_LibraryService.Method.SaveRoom.descriptor)
    }
    public func getSavedRoom(_ request: Appljamkit_V1_GetSavedRoomRequest) async throws
        -> Appljamkit_V1_GetSavedRoomResponse
    {
        try await unary(request, method: Appljamkit_V1_LibraryService.Method.GetSavedRoom.descriptor)
    }
    public func listSavedRooms() async throws -> Appljamkit_V1_ListSavedRoomsResponse {
        try await unary(
            Appljamkit_V1_ListSavedRoomsRequest(), method: Appljamkit_V1_LibraryService.Method.ListSavedRooms.descriptor
        )
    }
    public func deleteSavedRoom(_ request: Appljamkit_V1_DeleteSavedRoomRequest) async throws
        -> Appljamkit_V1_DeleteSavedRoomResponse
    {
        try await unary(request, method: Appljamkit_V1_LibraryService.Method.DeleteSavedRoom.descriptor)
    }
    public func openSavedRoom(_ request: Appljamkit_V1_OpenSavedRoomRequest) async throws
        -> Appljamkit_V1_OpenSavedRoomResponse
    {
        try await unary(request, method: Appljamkit_V1_LibraryService.Method.OpenSavedRoom.descriptor)
    }
    public func connect<Result: Sendable>(
        requestProducer: @Sendable @escaping (RPCWriter<Appljamkit_V1_ClientEvent>) async throws -> Void,
        onResponse: @Sendable @escaping (StreamingClientResponse<Appljamkit_V1_ServerEvent>) async throws -> Result
    ) async throws -> Result {
        try await channel.bidirectionalStreaming(
            request: StreamingClientRequest(metadata: authorization(), producer: requestProducer),
            descriptor: Appljamkit_V1_JamService.Method.Connect.descriptor,
            serializer: BoundedProtobufSerializer<Appljamkit_V1_ClientEvent>(),
            deserializer: BoundedProtobufDeserializer<Appljamkit_V1_ServerEvent>(), options: options(stream: true),
            onResponse: onResponse)
    }
}
