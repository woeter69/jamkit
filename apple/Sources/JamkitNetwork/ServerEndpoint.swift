import Foundation

#if canImport(Darwin)
    import Darwin
#else
    import Glibc
#endif

public enum ConnectionConfigurationError: Error, Equatable, Sendable {
    case invalidEndpoint
    case invalidCertificate
    case invalidTimeout
}

/// A canonical ASCII DNS name or unbracketed IP, never a resolver URI or authority override.
public struct ServerEndpoint: Sendable, Equatable, CustomStringConvertible {
    public let host: String
    public let port: Int
    let isIP: Bool

    public init(host: String, port: Int = 443) throws {
        guard (1...65535).contains(port), (1...253).contains(host.utf8.count),
            host.utf8.allSatisfy({ $0 > 32 && $0 < 127 }), !host.contains("%")
        else { throw ConnectionConfigurationError.invalidEndpoint }
        var ipv4 = in_addr()
        var ipv6 = in6_addr()
        let isIP = host.withCString { inet_pton(AF_INET, $0, &ipv4) == 1 || inet_pton(AF_INET6, $0, &ipv6) == 1 }
        if !isIP {
            let labels = host.split(separator: ".", omittingEmptySubsequences: false)
            let valid = labels.allSatisfy { label in
                (1...63).contains(label.utf8.count) && label.first != "-" && label.last != "-"
                    && label.utf8.allSatisfy {
                        (65...90).contains($0) || (97...122).contains($0) || (48...57).contains($0) || $0 == 45
                    }
            }
            guard valid, !host.allSatisfy({ $0.isNumber || $0 == "." }) else {
                throw ConnectionConfigurationError.invalidEndpoint
            }
        }
        self.host = host.lowercased()
        self.port = port
        self.isIP = isIP
    }

    public var description: String { host.contains(":") ? "[\(host)]:\(port)" : "\(host):\(port)" }
}
