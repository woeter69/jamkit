import JamkitProtocol
import XCTest

@testable import JamkitCore

final class ClockWindowTests: XCTestCase {
    private func add(
        _ window: inout ClockWindow, local: Int64, offset: Int64 = 1_000_000, rtt: Int64 = 2_000_000
    ) throws {
        let ticket = try window.begin(at: local)
        var reply = Appljamkit_V1_ClockReply()
        reply.probeID = ticket.id
        reply.clientSendElapsedNanos = local
        reply.serverReceiveElapsedNanos = local + offset + rtt / 2
        reply.serverSendElapsedNanos = reply.serverReceiveElapsedNanos
        XCTAssertTrue(try window.accept(clockID: "clock", reply: reply, received: local + rtt))
    }
    func testKnownOffsetRoundTripAgingAndConversion() throws {
        var window = ClockWindow()
        window.reset(clockID: "clock")
        for i in 0..<5 { try add(&window, local: Int64(i) * 10_000_000) }
        let estimate = try XCTUnwrap(window.estimate(at: 100_000_000))
        XCTAssertEqual(estimate.offsetNanos, 1_000_000)
        XCTAssertEqual(estimate.roundTripNanos, 2_000_000)
        XCTAssertEqual(try window.freshCount(at: 100_000_000), 5)
        XCTAssertEqual(estimate.samples, 3)
        XCTAssertGreaterThan(try estimate.uncertainty(at: 1_000_000_000), estimate.uncertaintyNanos)
        XCTAssertEqual(try estimate.serverTime(local: 100_000_000), 101_000_000)
        XCTAssertEqual(try estimate.localTime(server: 101_000_000), 100_000_000)
        XCTAssertFalse(estimate.fresh(at: 11_000_000_000))
        XCTAssertThrowsError(try estimate.uncertainty(at: 11_000_000_000))
        XCTAssertNil(try window.estimate(at: 11_000_000_000))
    }
    func testAsymmetricDelayAndServerProcessing() throws {
        // Offset 500, uplink 100, downlink 900, processing 20.
        let result = try ClockExchange(t1: 1000, t2: 1600, t3: 1620, t4: 2020).measure()
        XCTAssertEqual(result.rtt, 1000)
        XCTAssertEqual(result.offset, 100)
        XCTAssertLessThanOrEqual(abs(result.offset - 500), result.rtt / 2)
    }
    func testFasterHalfAndSixteenSampleLimit() throws {
        var window = ClockWindow()
        window.reset(clockID: "clock")
        for i in 0..<20 {
            try add(
                &window, local: 1_000_000_000 + Int64(i) * 10_000_000,
                offset: i % 2 == 0 ? 1_000_000 : 50_000_000, rtt: i % 2 == 0 ? 2_000_000 : 8_000_000)
        }
        let estimate = try XCTUnwrap(window.estimate(at: 1_300_000_000))
        XCTAssertEqual(try window.freshCount(at: 1_300_000_000), 16)
        XCTAssertEqual(estimate.samples, 8)
        XCTAssertEqual(estimate.offsetNanos, 1_000_000)
        XCTAssertEqual(estimate.jitterNanos, 0)
    }
    func testIdentityEchoAndDuplicateMatching() throws {
        var window = ClockWindow()
        XCTAssertThrowsError(try window.begin(at: 100))
        window.reset(clockID: "clock")
        let ticket = try window.begin(at: 100)
        var good = Appljamkit_V1_ClockReply()
        good.probeID = ticket.id
        good.clientSendElapsedNanos = 100
        good.serverReceiveElapsedNanos = 1000
        good.serverSendElapsedNanos = 1010
        var wrong = good
        wrong.probeID += 1
        XCTAssertFalse(try window.accept(clockID: "clock", reply: wrong, received: 200))
        wrong = good
        wrong.clientSendElapsedNanos = 99
        XCTAssertFalse(try window.accept(clockID: "clock", reply: wrong, received: 200))
        XCTAssertThrowsError(try window.accept(clockID: "other", reply: good, received: 200))
        XCTAssertTrue(try window.accept(clockID: "clock", reply: good, received: 200))
        XCTAssertFalse(try window.accept(clockID: "clock", reply: good, received: 200))
    }
    func testResetPreservesIDsAndDropsOldSamplesAndReply() throws {
        var window = ClockWindow()
        window.reset(clockID: "clock")
        try add(&window, local: 1_000_000_000)
        let old = try window.begin(at: 2_000_000_000)
        window.reset(clockID: "clock")
        XCTAssertNil(try window.estimate(at: 2_000_000_000))
        let new = try window.begin(at: 2_000_000_000)
        XCTAssertGreaterThan(new.id, old.id)
        var late = Appljamkit_V1_ClockReply()
        late.probeID = old.id
        late.clientSendElapsedNanos = old.sentNanos
        XCTAssertFalse(try window.accept(clockID: "clock", reply: late, received: 2_000_000_001))
        XCTAssertFalse(try window.canProbe(at: 2_000_000_001))
    }
    func testProbeTimeoutBoundaryAndLateReply() throws {
        var window = ClockWindow()
        window.reset(clockID: "clock")
        let old = try window.begin(at: 0)
        XCTAssertFalse(try window.canProbe(at: ClockLimits.probeTimeoutNanos))
        XCTAssertThrowsError(try window.begin(at: ClockLimits.probeTimeoutNanos))
        let new = try window.begin(at: ClockLimits.probeTimeoutNanos + 1)
        var late = Appljamkit_V1_ClockReply()
        late.probeID = old.id
        XCTAssertFalse(try window.accept(clockID: "clock", reply: late, received: new.sentNanos))
        XCTAssertFalse(try window.canProbe(at: new.sentNanos))
    }
    func testMalformedMatchedReplyConsumesPending() throws {
        var window = ClockWindow()
        window.reset(clockID: "clock")
        let ticket = try window.begin(at: 100)
        var bad = Appljamkit_V1_ClockReply()
        bad.probeID = ticket.id
        bad.clientSendElapsedNanos = ticket.sentNanos
        bad.serverReceiveElapsedNanos = 1000
        bad.serverSendElapsedNanos = 999
        XCTAssertThrowsError(try window.accept(clockID: "clock", reply: bad, received: 200))
        XCTAssertTrue(try window.canProbe(at: 200))
        XCTAssertEqual(try window.freshCount(at: 200), 0)
    }
    func testInvalidExchangesAndBackwardClock() throws {
        for exchange in [
            ClockExchange(t1: 100, t2: 1000, t3: 999, t4: 200),
            ClockExchange(t1: 100, t2: 1000, t3: 1200, t4: 200),
            ClockExchange(t1: 100, t2: -1, t3: 0, t4: 200),
            ClockExchange(t1: 100, t2: 1000, t3: 1001, t4: 99),
            ClockExchange(t1: 0, t2: 0, t3: 0, t4: ClockLimits.probeTimeoutNanos + 1),
            ClockExchange(t1: .min, t2: 1, t3: 2, t4: .max),
        ] { XCTAssertThrowsError(try exchange.measure()) }
        var window = ClockWindow()
        window.reset(clockID: "clock")
        XCTAssertThrowsError(try window.begin(at: -1))
        try add(&window, local: 1_000_000_000)
        XCTAssertThrowsError(try window.estimate(at: 1))
        _ = try window.begin(at: 2_000_000_000)
        XCTAssertThrowsError(try window.canProbe(at: 1))
    }
    func testFreshnessExactBoundaryAndObservationAge() throws {
        var window = ClockWindow()
        window.reset(clockID: "clock")
        try add(&window, local: 1_000_000_000, rtt: 0)
        let estimate = try XCTUnwrap(window.estimate(at: 1_000_000_000))
        XCTAssertEqual(try estimate.uncertainty(forObservation: 500_000_000, at: 1_000_000_000), 100_001)
        XCTAssertThrowsError(try estimate.uncertainty(forObservation: 2_000_000_000, at: 1_000_000_000))
        XCTAssertFalse(estimate.fresh(at: 999_999_999))
        XCTAssertTrue(estimate.fresh(at: 11_000_000_000))
        XCTAssertFalse(estimate.fresh(at: 11_000_000_001))
        XCTAssertNotNil(try window.estimate(at: 11_000_000_000))
        XCTAssertNil(try window.estimate(at: 11_000_000_001))
    }
    func testExtremeOffsetsAndCheckedConversions() throws {
        // Identical extreme samples average without summing offsets directly.
        var window = ClockWindow()
        window.reset(clockID: "clock")
        for local in 0..<16 { try add(&window, local: Int64(local), offset: .max - 20, rtt: 0) }
        let estimate = try XCTUnwrap(window.estimate(at: 16))
        XCTAssertEqual(estimate.offsetNanos, .max - 20)
        XCTAssertThrowsError(try estimate.serverTime(local: 100))
        XCTAssertThrowsError(try estimate.localTime(server: .min))
        XCTAssertThrowsError(try estimate.uncertainty(forObservation: .min, at: 16))
        let midpoint = try ClockExchange(t1: .max - 10, t2: 0, t3: 0, t4: .max - 10).measure()
        XCTAssertEqual(midpoint.offset, -Int64.max + 10)
    }
    func testJitterAndOldestSelectedSampleBoundUncertainty() throws {
        var window = ClockWindow()
        window.reset(clockID: "clock")
        try add(&window, local: 1_000_000_000, offset: 1_000_000)
        try add(&window, local: 2_000_000_000, offset: 1_000_100)
        try add(&window, local: 3_000_000_000, offset: 50_000_000, rtt: 8_000_000)
        let estimate = try XCTUnwrap(window.estimate(at: 4_000_000_000))
        XCTAssertEqual(estimate.offsetNanos, 1_000_050)
        XCTAssertEqual(estimate.jitterNanos, 50)
        XCTAssertEqual(estimate.oldestSampleNanos, 1_002_000_000)
        XCTAssertEqual(estimate.uncertaintyNanos, 1_000_000 + 50 + 599_600 + 1)
    }
}
