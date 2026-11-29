import GRPCCore
import GRPCProtobuf
import JamkitProtocol
import SwiftProtobuf

struct BoundedProtobufSerializer<Message: SwiftProtobuf.Message>: MessageSerializer {
    func serialize<Bytes: GRPCContiguousBytes>(_ message: Message) throws -> Bytes {
        let bytes: Bytes = try ProtobufSerializer<Message>().serialize(message)
        guard bytes.count <= WireLimits.maximumMessageBytes else {
            throw RPCError(code: .resourceExhausted, message: "Request exceeds message limit")
        }
        return bytes
    }
}

struct BoundedProtobufDeserializer<Message: SwiftProtobuf.Message>: MessageDeserializer {
    func deserialize<Bytes: GRPCContiguousBytes>(_ bytes: Bytes) throws -> Message {
        guard bytes.count <= WireLimits.maximumMessageBytes else {
            throw RPCError(code: .resourceExhausted, message: "Response exceeds message limit")
        }
        return try ProtobufDeserializer<Message>().deserialize(bytes)
    }
}
