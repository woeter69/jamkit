import XCTest

@testable import JamkitCore

final class DemoPCMTests: XCTestCase {
    func testCatalogMatchesTheOriginalAndroidSelections() throws {
        XCTAssertEqual(
            DemoCatalog.tracks.map(\.metadata.id), ["demo:copper-lines", "demo:blue-hour", "demo:slow-orbit"])
        XCTAssertEqual(DemoCatalog.tracks.map(\.metadata.title), ["Copper lines", "Blue hour", "Slow orbit"])
        XCTAssertTrue(
            DemoCatalog.tracks.allSatisfy { $0.metadata.durationMillis == 30_000 && $0.metadata.provider == "demo" })
        XCTAssertEqual(DemoCatalog.tracks[0].notes, [261.63, 329.63, 392.00, 523.25])
        XCTAssertEqual(DemoCatalog.tracks[1].notes, [220.00, 261.63, 329.63, 440.00])
        XCTAssertEqual(DemoCatalog.tracks[2].notes, [293.66, 349.23, 440.00, 587.33])
        XCTAssertEqual(try DemoCatalog.resolve("demo:blue-hour"), DemoCatalog.tracks[1])
    }
    func testSearchAndUnknownTracks() {
        XCTAssertEqual(DemoCatalog.search("  BLUE  ").map(\.id), ["demo:blue-hour"])
        XCTAssertEqual(DemoCatalog.search("").count, 3)
        XCTAssertTrue(DemoCatalog.search("unknown").isEmpty)
        XCTAssertThrowsError(try DemoCatalog.resolve("apple-music:any"))
        XCTAssertThrowsError(try DemoCatalog.resolve("demo:unknown"))
    }
    func testEveryTrackHasBoundedOriginalPCMAndFadedEndpoints() throws {
        for track in DemoCatalog.tracks {
            let pcm = try DemoPCM.render(track)
            XCTAssertEqual(pcm.samples.count, 661_500)
            XCTAssertEqual(pcm.track, track.metadata)
            XCTAssertEqual(pcm.samples.first, 0)
            XCTAssertEqual(pcm.samples.last, 0)
            let peak = pcm.samples.map { abs(Int($0)) }.max()!
            XCTAssertGreaterThan(peak, 3000)
            XCTAssertLessThanOrEqual(peak, 6226)
        }
    }
    func testKnownSamplesMatchIndependentFormulaWithinOneLeastSignificantBit() throws {
        let pcm = try DemoPCM.render(DemoCatalog.tracks[0])
        // Calculated independently with Python/libm from the Android formula.
        let golden = [
            0: 0, 1: 0, 100: 81, 1764: -915, 5000: 1899, 11025: -2640, 16537: 2701, 22050: -4580, 44100: 0, 661499: 0,
        ]
        for (frame, expected) in golden { XCTAssertLessThanOrEqual(abs(Int(pcm.samples[frame]) - expected), 1) }
    }
    func testMalformedSelectionsAreRejectedBeforeAllocation() {
        func selection(duration: Int64 = 30_000, notes: [Double] = [440], provider: String = "demo") -> DemoTrack {
            .init(
                metadata: .init(
                    id: "demo:custom", title: "Custom", artist: "Jamkit", provider: provider, durationMillis: duration),
                notes: notes)
        }
        for value in [
            selection(duration: 0), selection(duration: -1), selection(duration: 60_001), selection(duration: .max),
            selection(notes: []), selection(notes: [.nan]), selection(notes: [.infinity]), selection(notes: [19]),
            selection(notes: [8001]), selection(notes: Array(repeating: 440, count: 33)),
            selection(provider: "apple-music"),
        ] { XCTAssertThrowsError(try DemoPCM.render(value)) }
    }
    func testCancellationIsCheckedBeforeAndDuringSynthesis() throws {
        XCTAssertThrowsError(
            try DemoPCM.render(DemoCatalog.tracks[0], checkCancellation: { throw CancellationError() }))
        var calls = 0
        XCTAssertThrowsError(
            try DemoPCM.render(DemoCatalog.tracks[0]) {
                calls += 1
                if calls == 4 { throw CancellationError() }
            })
        XCTAssertEqual(calls, 4)
    }
    func testMaximumDurationIsBounded() throws {
        let track = DemoTrack(
            metadata: .init(id: "demo:maximum", title: "Maximum", artist: "Jamkit", durationMillis: 60_000),
            notes: [440])
        XCTAssertEqual(try DemoPCM.render(track).samples.count, 1_323_000)
    }
    func testElapsedFrameConversionHandlesSignedRangeWithoutOverflow() throws {
        XCTAssertEqual(try DemoPCM.frames(nanos: 0), 0)
        XCTAssertEqual(try DemoPCM.frames(nanos: 1_000_000), 22)
        XCTAssertEqual(try DemoPCM.frames(nanos: 1_000_000_000), 22_050)
        XCTAssertEqual(try DemoPCM.frames(nanos: .max), 203_375_353_412_647)
        XCTAssertThrowsError(try DemoPCM.frames(nanos: -1))
    }
}
