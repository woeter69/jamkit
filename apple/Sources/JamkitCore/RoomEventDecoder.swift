import JamkitProtocol
import SwiftProtobuf

public enum RoomDecodingError: Error, Equatable, Sendable {
    case messageTooLarge
}

public enum RoomEventDecoder {
    public static func decode(_ bytes: [UInt8]) throws -> Appljamkit_V1_ServerEvent {
        guard bytes.count <= WireLimits.maximumMessageBytes else { throw RoomDecodingError.messageTooLarge }
        return try Appljamkit_V1_ServerEvent(serializedBytes: bytes)
    }
}
