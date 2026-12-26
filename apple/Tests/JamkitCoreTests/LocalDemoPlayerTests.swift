import Foundation
import Observation
import XCTest

@testable import JamkitCore

@MainActor private final class LocalTestProvider: AudioProvider {
    var state = AudioSnapshot()
    let capabilities = AudioCapabilities(seeking: true, bestEffortDeadline: true)
    var delay = Duration.zero
    var active = 0
    var maximum = 0
    var plays: [Int64] = []
    var cancels = 0
    var fails = false
    func search(_ query: String) -> [AudioTrack] { DemoCatalog.search(query) }
    func resolve(_ id: String) throws -> AudioTrack { try DemoCatalog.resolve(id).metadata }
    func prepare(_ id: String) async throws {
        active += 1
        maximum = max(maximum, active)
        defer { active -= 1 }
        state.track = try resolve(id)
        state.status = .preparing
        do { try await Task.sleep(for: delay) } catch {
            cancels += 1
            throw error
        }
        if fails { throw DemoPCMError.invalidTrack }
        state.status = .ready
    }
    func playAt(elapsedNanos: Int64, positionMillis: Int64) {
        plays.append(positionMillis)
        state.status = .playing
        state.positionMillis = positionMillis
    }
    func pause() { if state.status == .playing { state.status = .paused } }
    func seek(positionMillis: Int64) { state.positionMillis = positionMillis }
}
@MainActor private final class LocalTestResource: LocalAudioResource {
    let audio = LocalTestProvider()
    var provider: any AudioProvider { audio }
    let emit: @MainActor @Sendable (LocalAudioEvent) -> Void
    var closed = false
    var holdsClose = false
    var waiter: CheckedContinuation<Void, Never>?
    init(_ emit: @escaping @MainActor @Sendable (LocalAudioEvent) -> Void) { self.emit = emit }
    func close() async {
        if holdsClose { await withCheckedContinuation { waiter = $0 } }
        closed = true
    }
}
@MainActor private final class LocalObservationProbe { var changed = false }

@MainActor
final class LocalDemoPlayerTests: XCTestCase {
    private var resources: [LocalTestResource] = []
    private func make(delay: Duration = .zero) -> LocalDemoPlayer {
        let player = LocalDemoPlayer(
            nowNanos: { 1_000_000_000 },
            makeResource: { [self] emit in
                let resource = LocalTestResource(emit)
                resource.audio.delay = delay
                resources.append(resource)
                return resource
            })
        addTeardownBlock { await player.close() }
        return player
    }
    private func wait(_ check: () -> Bool) async throws {
        let limit = ContinuousClock.now.advanced(by: .seconds(3))
        while ContinuousClock.now < limit {
            if check() { return }
            try await Task.sleep(for: .milliseconds(1))
        }
        XCTFail("Local player condition not reached")
        throw DemoPCMError.invalidTrack
    }
    func testLaunchIsSilentAndAnExplicitPlayPreparesTheSelection() async throws {
        let player = make()
        XCTAssertEqual(player.selected.id, "demo:copper-lines")
        XCTAssertTrue(resources.isEmpty)
        player.play()
        try await wait { player.phase == .playing }
        XCTAssertEqual(resources[0].audio.plays, [0])
        player.pause()
        XCTAssertFalse(player.wantsPlayback)
        XCTAssertEqual(resources[0].audio.state.status, .paused)
    }
    func testSelectionCancelsAndJoinsPreparationBeforeReplacement() async throws {
        let player = make(delay: .seconds(60))
        player.play()
        try await wait { resources.first?.audio.active == 1 }
        resources[0].audio.delay = .zero
        player.select("demo:blue-hour")
        try await wait { player.phase == .playing }
        XCTAssertEqual(resources[0].audio.maximum, 1)
        XCTAssertEqual(resources[0].audio.cancels, 1)
        XCTAssertEqual(resources[0].audio.state.track?.id, "demo:blue-hour")
    }
    func testPauseDuringPreparationNeverStartsOutput() async throws {
        let player = make(delay: .seconds(60))
        player.play()
        try await wait { resources.first?.audio.active == 1 }
        player.pause()
        try await wait { resources[0].audio.active == 0 }
        XCTAssertTrue(resources[0].audio.plays.isEmpty)
        XCTAssertEqual(player.phase, .paused)
    }
    func testSeekDuringPreparationIsAppliedAtStartAndPausedSeekDoesNotPlay() async throws {
        let player = make(delay: .milliseconds(30))
        player.play()
        try await wait { resources.first?.audio.active == 1 }
        player.seek(to: 12_000)
        try await wait { player.phase == .playing }
        XCTAssertEqual(resources[0].audio.plays, [12_000])
        player.pause()
        player.seek(to: 9000)
        XCTAssertEqual(resources[0].audio.plays.count, 1)
        player.refresh()
        XCTAssertEqual(player.positionMillis, 9000)
    }
    func testSilentForegroundRecoveryPublishesControlAvailability() {
        let player = make()
        player.setForeground(false)
        let probe = LocalObservationProbe()
        withObservationTracking {
            _ = player.canPlay
        } onChange: {
            MainActor.assumeIsolated { probe.changed = true }
        }
        player.setForeground(true)
        XCTAssertTrue(player.canPlay)
        XCTAssertTrue(probe.changed)
        XCTAssertTrue(resources.isEmpty)
    }
    func testSeekCannotReachInactiveUnavailableResetOrFailedAudio() async throws {
        for blocked in 0..<4 {
            let player = make()
            player.play()
            try await wait { player.phase == .playing }
            let resource = try XCTUnwrap(resources.last)
            player.seek(to: 7000)
            switch blocked {
            case 0: player.setForeground(false)
            case 1: resource.emit(.servicesLost)
            case 2: resource.emit(.restartRequired)
            default:
                resource.audio.state.status = .failed
                player.refresh()
            }
            let phase = player.phase
            player.seek(to: 19_000)
            XCTAssertEqual(resource.audio.state.positionMillis, 7000)
            XCTAssertEqual(player.positionMillis, 7000)
            XCTAssertEqual(player.phase, phase)
            XCTAssertEqual(resource.audio.plays.count, 1)
        }
    }
    func testResetNeedsAnExplicitReopenAndDiscardsOldSourceCallbacks() async throws {
        let player = make()
        player.play()
        try await wait { player.phase == .playing }
        resources[0].emit(.restartRequired)
        XCTAssertEqual(player.phase, .restartRequired)
        XCTAssertFalse(player.canPlay)
        player.play()
        XCTAssertEqual(resources.count, 1)
        player.restartAudio()
        try await wait { resources.count == 2 && player.phase == .playing }
        XCTAssertTrue(resources[0].closed)
        resources[0].emit(.restartRequired)
        XCTAssertEqual(player.phase, .playing)
    }
    func testExplicitRetryReplacesFailedAudioAndKeepsItsObservedPosition() async throws {
        let player = make()
        player.play()
        try await wait { player.phase == .playing }
        resources[0].audio.state.positionMillis = 13_000
        resources[0].audio.state.status = .failed
        player.refresh()
        XCTAssertEqual(player.phase, .failed)
        player.play()
        try await wait { resources.count == 2 && player.phase == .playing }
        XCTAssertTrue(resources[0].closed)
        XCTAssertEqual(resources[1].audio.plays, [13_000])
    }
    func testInactivityAndUnavailableServicesCannotStartPlayback() async throws {
        let player = make()
        player.play()
        try await wait { player.phase == .playing }
        player.setForeground(false)
        player.play()
        XCTAssertEqual(resources[0].audio.plays.count, 1)
        player.setForeground(true)
        XCTAssertFalse(player.wantsPlayback)
        resources[0].emit(.servicesLost)
        player.restartAudio()
        XCTAssertFalse(player.canPlay)
        XCTAssertEqual(resources.count, 1)
    }
    func testConcurrentCloseWaitsForNativeResourceCleanup() async throws {
        let player = make()
        player.play()
        try await wait { player.phase == .playing }
        resources[0].holdsClose = true
        var finished = 0
        let first = Task {
            await player.close()
            finished += 1
        }
        try await wait { resources[0].waiter != nil }
        let second = Task {
            await player.close()
            finished += 1
        }
        try await Task.sleep(for: .milliseconds(10))
        XCTAssertEqual(finished, 0)
        resources[0].waiter?.resume()
        await first.value
        await second.value
        XCTAssertEqual(finished, 2)
        XCTAssertTrue(resources[0].closed)
        XCTAssertEqual(player.phase, .closed)
    }
    func testRepeatAndNextPreserveSelectionAndPlaybackIntent() async throws {
        let player = make()
        player.next()
        XCTAssertEqual(player.selected.id, "demo:blue-hour")
        XCTAssertTrue(resources.isEmpty)
        player.play()
        try await wait { player.phase == .playing }
        player.repeatMode = .one
        resources[0].audio.state.status = .ended
        player.refresh()
        try await wait { resources[0].audio.plays.count == 2 }
        XCTAssertEqual(resources[0].audio.plays.last, 0)
        player.next()
        try await wait { resources[0].audio.state.track?.id == "demo:slow-orbit" && player.phase == .playing }
    }
    func testSavedDemosIgnoreUnknownIDsAndPersistOnlyCatalogSelections() {
        var saved: [String] = []
        let player = LocalDemoPlayer(
            nowNanos: { 0 }, savedIDs: ["unknown", "demo:blue-hour"], save: { saved = $0 },
            makeResource: {
                _ in fatalError("No audio at launch")
            })
        XCTAssertEqual(player.savedIDs, ["demo:blue-hour"])
        player.toggleSaved("unknown")
        XCTAssertTrue(saved.isEmpty)
        player.toggleSaved("demo:copper-lines")
        XCTAssertEqual(saved, ["demo:blue-hour", "demo:copper-lines"])
    }
    func testRunCancellationClosesTheOwnedResource() async throws {
        let player = make()
        let runner = Task { await player.run() }
        player.play()
        try await wait { player.phase == .playing }
        runner.cancel()
        await runner.value
        XCTAssertTrue(resources[0].closed)
        XCTAssertEqual(player.phase, .closed)
    }
}
