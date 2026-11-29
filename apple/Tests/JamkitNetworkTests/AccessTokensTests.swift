import XCTest

@testable import JamkitNetwork

final class AccessTokensTests: XCTestCase {
    func testTokenFormatAndRedaction() {
        XCTAssertTrue(validAccessToken("abc.DEF-_/~+=012"))
        for invalid in ["", "a b", "a\nb", "a\rb", "a:b", "é", String(repeating: "a", count: 4097)] {
            XCTAssertFalse(validAccessToken(invalid))
        }
        XCTAssertEqual(String(describing: MemoryAccessTokens()), "MemoryAccessTokens(redacted)")
        XCTAssertEqual(String(reflecting: MemoryAccessTokens()), "MemoryAccessTokens(redacted)")
    }
}
