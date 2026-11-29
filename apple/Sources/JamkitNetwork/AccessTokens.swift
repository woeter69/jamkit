import GRPCCore

public protocol AccessTokenSource: Sendable {
    /// Return promptly; perform sign-in and refresh outside RPC credential lookup.
    func currentToken() async throws -> String?
}

public actor MemoryAccessTokens: AccessTokenSource, CustomStringConvertible, CustomDebugStringConvertible {
    private var token: String?

    public init() {}
    public func replace(_ token: String) throws {
        guard validAccessToken(token) else {
            throw RPCError(code: .unauthenticated, message: "Invalid access token format")
        }
        self.token = token
    }
    public func clear() { token = nil }
    public func currentToken() -> String? { token }
    nonisolated public var description: String { "MemoryAccessTokens(redacted)" }
    nonisolated public var debugDescription: String { description }
}

func validAccessToken(_ token: String) -> Bool {
    let bytes = token.utf8
    return (1...4096).contains(bytes.count)
        && bytes.allSatisfy {
            (65...90).contains($0) || (97...122).contains($0) || (48...57).contains($0)
                || [45, 46, 95, 126, 43, 47, 61].contains($0)
        }
}
