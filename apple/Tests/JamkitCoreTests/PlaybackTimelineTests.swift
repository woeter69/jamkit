import JamkitProtocol
import XCTest

@testable import JamkitCore

final class PlaybackTimelineTests: XCTestCase {
    func testPlayingUsesReferenceAndResumedPositionAndClampsAtEnd() throws {
        var state = Appljamkit_V1_PlaybackState()
        state.status = .playing
        state.positionMillis = 7000
        state.referenceServerElapsedNanos = 2_000_000_000
        XCTAssertEqual(try PlaybackTimeline.position(state, serverNow: 3_500_000_000, durationMillis: 30_000), 8500)
        XCTAssertEqual(try PlaybackTimeline.position(state, serverNow: .max, durationMillis: 30_000), 30_000)
    }
    func testBeforeScheduleAndPausedDoNotProgress() throws {
        var state = Appljamkit_V1_PlaybackState()
        state.status = .scheduled
        state.positionMillis = 7000
        state.referenceServerElapsedNanos = 2_000_000_000
        XCTAssertEqual(try PlaybackTimeline.position(state, serverNow: 1_000_000_000, durationMillis: 30_000), 7000)
        state.status = .paused
        XCTAssertEqual(try PlaybackTimeline.position(state, serverNow: 10_000_000_000, durationMillis: 30_000), 7000)
    }
    func testInvalidPositionDurationAndTimestampAreRejected() {
        var state = Appljamkit_V1_PlaybackState()
        XCTAssertThrowsError(try PlaybackTimeline.position(state, serverNow: -1, durationMillis: 30_000))
        XCTAssertThrowsError(try PlaybackTimeline.position(state, serverNow: 0, durationMillis: 0))
        XCTAssertThrowsError(try PlaybackTimeline.position(state, serverNow: 0, durationMillis: 86_400_001))
        state.positionMillis = -1
        XCTAssertThrowsError(try PlaybackTimeline.position(state, serverNow: 0, durationMillis: 30_000))
        state.positionMillis = 30_001
        XCTAssertThrowsError(try PlaybackTimeline.position(state, serverNow: 0, durationMillis: 30_000))
        state.positionMillis = 0
        state.referenceServerElapsedNanos = -1
        XCTAssertThrowsError(try PlaybackTimeline.position(state, serverNow: 0, durationMillis: 30_000))
    }
    func testSharedElapsedClockHasOneRetainedOrigin() async throws {
        let clock = ElapsedClock()
        let copy = clock
        let before = clock.nanos()
        try await Task.sleep(for: .milliseconds(1))
        XCTAssertGreaterThanOrEqual(copy.nanos(), before)
        XCTAssertGreaterThanOrEqual(before, 0)
    }
}
