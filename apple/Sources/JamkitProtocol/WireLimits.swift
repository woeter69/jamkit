/// Matches the standalone server's inbound and outbound gRPC message limit.
/// Transports and decoders must apply this limit before accepting payloads.
public enum WireLimits {
    public static let maximumMessageBytes = 64 * 1024
}
