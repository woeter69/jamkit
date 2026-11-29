import JamkitCore
import JamkitProtocol
import XCTest

@testable import JamkitNetwork

func playbackRemote(
    _ status: Appljamkit_V1_PlaybackStatus = .preparing, generation: UInt64 = 1,
    reference: Int64 = 2_000_000_000, start: Int64 = 0, position: Int64 = 0, version: UInt64 = 3
) -> Appljamkit_V1_PlaybackState {
    var p = Appljamkit_V1_PlaybackState()
    p.clockID = "clock"
    p.roomSessionID = "session"
    p.trackID = "demo:test"
    p.provider = "demo"
    p.durationMillis = 30_000
    p.generation = generation
    p.stateVersion = version
    p.status = status
    p.positionMillis = position
    p.referenceServerElapsedNanos = reference
    p.scheduledStartElapsedNanos = start
    return p
}
func playbackEstimate(at now: Int64, rtt: Int64 = 0) throws -> ClockEstimate {
    var window = ClockWindow()
    window.reset(clockID: "clock")
    for index in 0..<5 {
        let sent = now - rtt - 10_000_000 + Int64(index) * 1_000_000
        let ticket = try window.begin(at: sent)
        var reply = Appljamkit_V1_ClockReply()
        reply.probeID = ticket.id
        reply.clientSendElapsedNanos = sent
        reply.serverReceiveElapsedNanos = sent + 1_000_000_000 + rtt / 2
        reply.serverSendElapsedNanos = reply.serverReceiveElapsedNanos
        try window.accept(clockID: "clock", reply: reply, received: sent + rtt)
    }
    return try XCTUnwrap(window.estimate(at: now))
}
func playbackRoom(_ playback: Appljamkit_V1_PlaybackState = playbackRemote(), at now: Int64 = 1_000_000_000)
    throws -> RoomSessionState
{
    var value = RoomSessionState()
    value.connection = .ready
    value.room = sessionSnapshot().snapshot
    value.room?.playback = playback
    value.clock = try playbackEstimate(at: now)
    value.clockSamples = 5
    value.clockRevision = 1
    return value
}

@MainActor
final class PlaybackTestConnection: RoomPlaybackConnection {
    var state: RoomSessionState
    var signals: [Appljamkit_V1_ClientEvent] = []
    var acceptsSignals = true
    var holdsResets = false
    var publishesResets = true
    var rejectsResets = false
    private(set) var resets = 0
    private var waiters: [CheckedContinuation<Void, Never>] = []
    private var observers: [AsyncStream<RoomSessionState>.Continuation] = []
    init(_ state: RoomSessionState) { self.state = state }
    func updates() -> AsyncStream<RoomSessionState> {
        let (stream, continuation) = AsyncStream<RoomSessionState>.makeStream(bufferingPolicy: .bufferingNewest(1))
        observers.append(continuation)
        continuation.yield(state)
        return stream
    }
    func publish(_ value: RoomSessionState) {
        state = value
        for observer in observers { observer.yield(value) }
    }
    func change(_ body: (inout RoomSessionState) -> Void) {
        var next = state
        body(&next)
        publish(next)
    }
    func setPlayback(_ playback: Appljamkit_V1_PlaybackState) { change { $0.room?.playback = playback } }
    func sendSignal(_ event: Appljamkit_V1_ClientEvent) -> Bool {
        if acceptsSignals { signals.append(event) }
        return acceptsSignals
    }
    func resamplePlaybackClock() async -> UInt64? {
        resets += 1
        if holdsResets { await withCheckedContinuation { waiters.append($0) } }
        if rejectsResets { return nil }
        state.clock = nil
        state.clockSamples = 0
        state.clockRevision += 1
        state.driftFeedback = nil
        if publishesResets { publish(state) }
        return state.clockRevision
    }
    func releaseResets() {
        holdsResets = false
        let waiting = waiters
        waiters.removeAll()
        for waiter in waiting { waiter.resume() }
    }
    func finish() {
        releaseResets()
        for observer in observers { observer.finish() }
        observers.removeAll()
    }
}

@MainActor
final class PlaybackTestProvider: AudioProvider {
    private var snapshot = AudioSnapshot()
    var advanceObservation: (@Sendable () -> Void)?
    var state: AudioSnapshot {
        get {
            var result = snapshot
            if result.status == .playing, let advanceObservation {
                advanceObservation()
                result.observedElapsedNanos = clock()
            }
            return result
        }
        set { snapshot = newValue }
    }
    var capabilities = AudioCapabilities(seeking: true, bestEffortDeadline: true)
    let clock: @Sendable () -> Int64
    var preparationDelay = Duration.zero
    var failsPreparation = false
    var preparations: [String] = []
    var arms: [(time: Int64, position: Int64)] = []
    var seeks: [Int64] = []
    var pending: (time: Int64, position: Int64)?
    private var scheduledStart: Task<Void, Never>?
    var cancellations = 0
    var activePreparations = 0
    var maximumPreparations = 0
    var pauses = 0
    let track = AudioTrack(id: "demo:test", title: "Original test", artist: "Jamkit", durationMillis: 30_000)
    init(clock: @escaping @Sendable () -> Int64) { self.clock = clock }
    func search(_ query: String) -> [AudioTrack] { [track].filter { query.isEmpty || $0.title.contains(query) } }
    func resolve(_ id: String) throws -> AudioTrack {
        guard id == track.id else { throw SyncPlaybackFailure.unsupportedTrack }
        return track
    }
    func prepare(_ id: String) async throws {
        preparations.append(id)
        activePreparations += 1
        maximumPreparations = max(maximumPreparations, activePreparations)
        defer { activePreparations -= 1 }
        state.track = try resolve(id)
        state.status = .preparing
        do { try await Task.sleep(for: preparationDelay) } catch {
            cancellations += 1
            throw error
        }
        state.status = failsPreparation ? .failed : .ready
    }
    func playAt(elapsedNanos: Int64, positionMillis: Int64) {
        scheduledStart?.cancel()
        arms.append((elapsedNanos, positionMillis))
        pending = (elapsedNanos, positionMillis)
        render()
        if pending != nil {
            let delay = max(0, elapsedNanos - clock())
            scheduledStart = Task {
                do { try await Task.sleep(for: .nanoseconds(delay)) } catch { return }
                guard !Task.isCancelled else { return }
                self.render()
            }
        }
    }
    func render() {
        if let pending, clock() >= pending.time {
            self.pending = nil
            state.status = .playing
            state.positionMillis = pending.position
            state.observedElapsedNanos = clock()
        }
    }
    func pause() {
        scheduledStart?.cancel()
        scheduledStart = nil
        pauses += 1
        pending = nil
        if state.status == .playing { state.status = .paused }
    }
    func seek(positionMillis: Int64) {
        seeks.append(positionMillis)
        state.positionMillis = positionMillis
        state.observedElapsedNanos = clock()
    }
}

@MainActor
func waitForPlayback(
    file: StaticString = #filePath, line: UInt = #line, _ condition: @MainActor () -> Bool
) async throws {
    let deadline = ContinuousClock.now.advanced(by: .seconds(3))
    while ContinuousClock.now < deadline {
        if condition() { return }
        try await Task.sleep(for: .milliseconds(1))
    }
    XCTFail("Playback condition not reached", file: file, line: line)
    throw SessionTestError.timeout
}

@MainActor
final class RoomPlaybackControllerTests: XCTestCase {
    private func clock() -> SessionTestClock {
        let value = SessionTestClock()
        value.set(1_000_000_000)
        return value
    }
    private func start(
        _ connection: PlaybackTestConnection, provider: PlaybackTestProvider, clock: SessionTestClock,
        timeout: Duration = .seconds(10)
    ) throws -> RoomPlaybackController {
        let controller = try RoomPlaybackController(
            connection: connection, provider: provider, nowNanos: { clock.now() }, preparationTimeout: timeout)
        let task = Task { try await controller.run() }
        addTeardownBlock {
            await connection.finish()
            await controller.close()
            _ = try? await task.value
        }
        return controller
    }
    func testReadinessWaitsForPreparationAndFiveFreshSamples() async throws {
        let clock = clock()
        var initial = try playbackRoom()
        initial.clockSamples = 4
        let connection = PlaybackTestConnection(initial)
        let provider = PlaybackTestProvider { clock.now() }
        provider.preparationDelay = .milliseconds(30)
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { controller.state.phase == .waitingForClock }
        XCTAssertEqual(provider.preparations.count, 1)
        XCTAssertTrue(connection.signals.isEmpty)
        connection.change { $0.clockSamples = 5 }
        try await waitForPlayback { connection.signals.count == 1 }
        XCTAssertTrue(connection.signals[0].readiness.ready)
        XCTAssertEqual(connection.signals[0].readiness.generation, 1)
        XCTAssertEqual(connection.signals[0].clockID, "clock")
        XCTAssertEqual(connection.signals[0].roomSessionID, "session")
        XCTAssertTrue(provider.arms.isEmpty)
    }
    func testScheduleMapsDeadlineAndPlayingTransitionDoesNotRearm() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.scheduled, start: 2_500_000_000)))
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.arms.count == 1 }
        XCTAssertEqual(provider.arms[0].time, 1_500_000_000)
        clock.set(1_500_000_000)
        provider.render()
        connection.setPlayback(playbackRemote(.playing, reference: 2_500_000_000))
        try await waitForPlayback { controller.state.phase == .playing }
        XCTAssertEqual(provider.preparations.count, 1)
        XCTAssertEqual(provider.arms.count, 1)
    }
    func testLateSnapshotCatchesUpFromResumedPosition() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(
            try playbackRoom(playbackRemote(.playing, reference: 500_000_000, position: 7000)))
        let provider = PlaybackTestProvider { clock.now() }
        _ = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.arms.count == 1 }
        XCTAssertEqual(provider.arms[0].time, 1_000_000_000)
        XCTAssertEqual(provider.arms[0].position, 8500)
    }
    func testNewGenerationCancelsAndJoinsSlowPreparation() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom())
        let provider = PlaybackTestProvider { clock.now() }
        provider.preparationDelay = .seconds(60)
        _ = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.activePreparations == 1 }
        provider.preparationDelay = .zero
        connection.setPlayback(playbackRemote(generation: 2))
        try await waitForPlayback { connection.signals.count == 1 }
        XCTAssertEqual(provider.cancellations, 1)
        XCTAssertEqual(provider.maximumPreparations, 1)
        XCTAssertEqual(connection.signals[0].readiness.generation, 2)
        XCTAssertTrue(provider.arms.isEmpty)
    }
    func testPauseAndDisconnectCancelArmedStart() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.scheduled, start: 2_500_000_000)))
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.pending != nil }
        connection.setPlayback(playbackRemote(.paused, position: 9000))
        try await waitForPlayback { controller.state.phase == .paused }
        XCTAssertNil(provider.pending)
        XCTAssertEqual(provider.seeks.last, 9000)
        connection.change { $0.connection = .reconnecting }
        try await waitForPlayback { controller.state.phase == .disconnected }
        clock.set(2_000_000_000)
        provider.render()
        XCTAssertNotEqual(provider.state.status, .playing)
    }
    func testStaleClockPausesAndFreshClockCatchesUpWithoutPreparingAgain() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.playing)))
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.arms.count == 1 }
        clock.set(12_000_000_000)
        try await waitForPlayback { controller.state.phase == .waitingForClock }
        XCTAssertEqual(provider.state.status, .paused)
        let estimate = try playbackEstimate(at: clock.now())
        connection.change { $0.clock = estimate }
        try await waitForPlayback { provider.arms.count == 2 }
        XCTAssertEqual(provider.preparations.count, 1)
        XCTAssertEqual(provider.arms.last?.position, 11_000)
    }
    func testNetworkBarrierPausesBeforeSuspendedResetAndWaitsForPublishedRevision() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.scheduled, start: 2_500_000_000)))
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.pending != nil }
        connection.holdsResets = true
        connection.publishesResets = false
        let reset = Task { await controller.networkChanged() }
        try await waitForPlayback { connection.resets == 1 }
        XCTAssertNil(provider.pending)
        connection.releaseResets()
        await reset.value
        try await Task.sleep(for: .milliseconds(30))
        XCTAssertEqual(provider.arms.count, 1)
        XCTAssertEqual(controller.state.phase, .waitingForClock)
        connection.publish(connection.state)
        connection.change {
            $0.clock = try? playbackEstimate(at: clock.now())
            $0.clockSamples = 5
        }
        try await waitForPlayback { provider.arms.count == 2 }
    }
    func testOverlappingInvalidationsWaitForAllResetsAndBackgroundPreventsOutput() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.playing)))
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.arms.count == 1 }
        connection.holdsResets = true
        let first = Task { await controller.networkChanged() }
        let second = Task { await controller.setForeground(false) }
        try await waitForPlayback { connection.resets == 2 }
        XCTAssertNil(provider.pending)
        connection.releaseResets()
        await first.value
        await second.value
        connection.change {
            $0.clock = try? playbackEstimate(at: clock.now())
            $0.clockSamples = 5
        }
        try await waitForPlayback { controller.state.phase == .background }
        XCTAssertEqual(provider.arms.count, 1)
        await controller.setForeground(true)
        connection.change {
            $0.clock = try? playbackEstimate(at: clock.now())
            $0.clockSamples = 5
        }
        try await waitForPlayback { provider.arms.count == 2 }
    }
    func testUnsupportedTrackDurationCapabilityAndFailedPreparationCannotReady() async throws {
        for mode in 0..<4 {
            let clock = clock()
            var remote = playbackRemote()
            if mode == 0 { remote.provider = "apple-music" }
            if mode == 1 { remote.durationMillis = 29_000 }
            let connection = PlaybackTestConnection(try playbackRoom(remote))
            let provider = PlaybackTestProvider { clock.now() }
            if mode == 2 { provider.capabilities = AudioCapabilities(seeking: false, bestEffortDeadline: true) }
            if mode == 3 { provider.failsPreparation = true }
            let controller = try start(connection, provider: provider, clock: clock)
            try await waitForPlayback { controller.state.phase == .failed }
            XCTAssertTrue(connection.signals.isEmpty)
            XCTAssertTrue(provider.arms.isEmpty)
            await controller.close()
        }
    }
    func testPreparationTimeoutAndSignalQueueFailureAreExplicit() async throws {
        for preparation in [true, false] {
            let clock = clock()
            let connection = PlaybackTestConnection(try playbackRoom())
            let provider = PlaybackTestProvider { clock.now() }
            if preparation { provider.preparationDelay = .seconds(60) } else { connection.acceptsSignals = false }
            let controller = try start(connection, provider: provider, clock: clock, timeout: .milliseconds(10))
            try await waitForPlayback { controller.state.phase == .failed }
            XCTAssertEqual(controller.state.failure, preparation ? .preparation : .signalQueue)
            XCTAssertEqual(provider.activePreparations, 0)
            XCTAssertTrue(provider.arms.isEmpty)
            await controller.close()
        }
    }
    func testEndCloseAndSingleUseNeverSendPlayCommands() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.scheduled, start: 2_500_000_000)))
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.pending != nil }
        connection.setPlayback(playbackRemote(.ended, position: 30_000))
        try await waitForPlayback { controller.state.phase == .ended }
        XCTAssertNil(provider.pending)
        XCTAssertEqual(provider.seeks.last, 30_000)
        await controller.close()
        XCTAssertEqual(controller.state.phase, .closed)
        do {
            try await controller.run()
            XCTFail("Second run accepted")
        } catch { XCTAssertTrue(error is RoomPlaybackError) }
        XCTAssertFalse(connection.signals.contains { if case .play? = $0.payload { true } else { false } })
    }
    func testBackwardsClockAndExcessiveScheduleLeadFailWithoutOutput() async throws {
        for backwards in [true, false] {
            let clock = clock()
            let connection = PlaybackTestConnection(
                try playbackRoom(playbackRemote(.scheduled, start: backwards ? 2_500_000_000 : 40_000_000_000)))
            let provider = PlaybackTestProvider { clock.now() }
            let controller = try start(connection, provider: provider, clock: clock)
            if backwards {
                try await waitForPlayback { provider.pending != nil }
                clock.set(999_999_999)
            }
            try await waitForPlayback { controller.state.phase == .failed }
            XCTAssertEqual(controller.state.failure, .timing)
            XCTAssertNil(provider.pending)
            await controller.close()
        }
    }

    func testUncertainClockWaitsUntilQualityImproves() async throws {
        let clock = clock()
        var value = try playbackRoom()
        value.clock = try playbackEstimate(at: clock.now(), rtt: 120_000_000)
        let connection = PlaybackTestConnection(value)
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { controller.state.phase == .waitingForClock }
        XCTAssertTrue(connection.signals.isEmpty)
        connection.change { $0.clock = try? playbackEstimate(at: clock.now()) }
        try await waitForPlayback { connection.signals.count == 1 }
    }

    func testDriftUsesObservationTimeAndRejectsOldFutureAndDuplicateFrames() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.playing)))
        let provider = PlaybackTestProvider { clock.now() }
        _ = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { connection.signals.count == 1 }
        XCTAssertEqual(connection.signals[0].drift.observedServerElapsedNanos, 2_000_000_000)
        clock.set(2_200_000_000)
        provider.state.observedElapsedNanos = 2_100_000_000
        provider.state.positionMillis = 1200
        try await waitForPlayback { connection.signals.count == 2 }
        XCTAssertEqual(connection.signals[1].drift.observedServerElapsedNanos, 3_100_000_000)
        XCTAssertEqual(connection.signals[1].drift.playbackStateVersion, 3)
        XCTAssertEqual(connection.signals[1].drift.reportedPositionMillis, 1200)
        clock.set(3_200_000_000)
        provider.state.observedElapsedNanos = 3_300_000_000  // Future frame.
        try await Task.sleep(for: .milliseconds(120))
        XCTAssertEqual(connection.signals.count, 2)
        provider.state.observedElapsedNanos = 2_100_000_000  // Old duplicate.
        try await Task.sleep(for: .milliseconds(120))
        XCTAssertEqual(connection.signals.count, 2)
        provider.state.observedElapsedNanos = 3_100_000_000
        try await waitForPlayback { connection.signals.count == 3 }
    }

    func testCorrectionsRequireCurrentEpochVersionFreshnessAndCooldown() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.playing, position: 1000)))
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { controller.state.phase == .playing }
        func feedback(_ count: UInt64, version: UInt64 = 3, received: Int64? = nil, epoch: String = "clock") {
            var assessment = Appljamkit_V1_DriftAssessment()
            assessment.action = .suggestSeek
            assessment.playbackStateVersion = version
            assessment.correctionCount = count
            assessment.observedServerElapsedNanos = clock.now() + 1_000_000_000
            connection.change {
                $0.driftFeedback = RoomDriftFeedback(
                    assessment: assessment, receivedNanos: received ?? clock.now(), clockID: epoch,
                    roomSessionID: "session")
            }
        }
        feedback(1, version: 2)
        try await Task.sleep(for: .milliseconds(120))
        XCTAssertTrue(provider.seeks.isEmpty)
        feedback(2, epoch: "old-clock")
        try await Task.sleep(for: .milliseconds(120))
        XCTAssertTrue(provider.seeks.isEmpty)
        feedback(3)
        try await waitForPlayback { provider.seeks.count == 1 }
        XCTAssertEqual(provider.seeks[0], 1000)
        clock.set(2_000_000_000)
        feedback(4)
        try await Task.sleep(for: .milliseconds(120))
        XCTAssertEqual(provider.seeks.count, 1)
        clock.set(6_000_000_000)
        feedback(5, received: 1_000_000_000)  // Expired receipt.
        try await Task.sleep(for: .milliseconds(120))
        XCTAssertEqual(provider.seeks.count, 1)
        feedback(6)
        try await waitForPlayback { provider.seeks.count == 2 }
        XCTAssertEqual(provider.seeks[1], 6000)
        XCTAssertEqual(controller.state.corrections, 2)
    }

    func testCloseBeforeRunAndCancellationJoinPreparationAndFinishObservers() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom())
        let provider = PlaybackTestProvider { clock.now() }
        provider.preparationDelay = .seconds(60)
        let controller = try RoomPlaybackController(
            connection: connection, provider: provider, nowNanos: { clock.now() })
        var streams: [AsyncStream<SyncPlaybackState>] = []
        for _ in 0..<8 { streams.append(try controller.updates()) }
        XCTAssertThrowsError(try controller.updates())
        let runner = Task { try await controller.run() }
        try await waitForPlayback { provider.activePreparations == 1 }
        runner.cancel()
        try await runner.value
        XCTAssertEqual(provider.activePreparations, 0)
        XCTAssertEqual(controller.state.phase, .closed)
        var iterator = streams[0].makeAsyncIterator()
        let last = await iterator.next()
        XCTAssertEqual(last?.phase, .closed)
        let end = await iterator.next()
        XCTAssertNil(end)
        let other = try RoomPlaybackController(connection: connection, provider: provider, nowNanos: { clock.now() })
        await other.close()
        try await other.run()
        XCTAssertEqual(other.state.phase, .closed)
        connection.finish()
    }

    func testScheduleReceivedDuringPreparationIsNotLost() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom())
        let provider = PlaybackTestProvider { clock.now() }
        provider.preparationDelay = .milliseconds(30)
        _ = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.activePreparations == 1 }
        connection.setPlayback(playbackRemote(.scheduled, start: 2_500_000_000))
        try await waitForPlayback { provider.arms.count == 1 }
        XCTAssertEqual(provider.preparations.count, 1)
        XCTAssertTrue(connection.signals.isEmpty)
    }

    func testObservationCapturedDuringProviderReadIsNotFutureDated() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.playing)))
        let provider = PlaybackTestProvider { clock.now() }
        provider.advanceObservation = { clock.set(clock.now() + 1_000_000) }
        _ = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { !connection.signals.isEmpty }
        XCTAssertGreaterThan(connection.signals[0].drift.observedServerElapsedNanos, 2_000_000_000)
    }

    func testRejectedOverlappingResetsDoNotPreventNextRecoveredClockRevision() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom(playbackRemote(.playing)))
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { provider.arms.count == 1 }
        connection.change { $0.connection = .reconnecting }
        try await waitForPlayback { controller.state.phase == .disconnected }
        connection.rejectsResets = true
        await controller.networkChanged()
        await controller.networkChanged()
        connection.change {
            $0.connection = .ready
            $0.clockRevision += 1
        }
        try await waitForPlayback { provider.arms.count == 2 }
        XCTAssertEqual(provider.preparations.count, 1)
    }

    func testExplicitResumeRetriesFailedLocalReadinessAfterCalibration() async throws {
        let clock = clock()
        let connection = PlaybackTestConnection(try playbackRoom())
        connection.acceptsSignals = false
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { controller.state.phase == .failed }
        connection.acceptsSignals = true
        await controller.resume()
        connection.change {
            $0.clock = try? playbackEstimate(at: clock.now())
            $0.clockSamples = 5
        }
        try await waitForPlayback { connection.signals.count == 1 }
        XCTAssertTrue(connection.signals[0].readiness.ready)
        XCTAssertEqual(provider.preparations.count, 1)
    }

    func testScheduleWaitsForClockFreshThroughItsDeadline() async throws {
        let clock = clock()
        let oldEstimate = try playbackEstimate(at: clock.now())
        clock.set(10_900_000_000)
        var initial = try playbackRoom(playbackRemote(.scheduled, start: 12_400_000_000), at: clock.now())
        initial.clock = oldEstimate
        let connection = PlaybackTestConnection(initial)
        let provider = PlaybackTestProvider { clock.now() }
        let controller = try start(connection, provider: provider, clock: clock)
        try await waitForPlayback { controller.state.phase == .waitingForClock }
        XCTAssertTrue(provider.arms.isEmpty)
        connection.change { $0.clock = try? playbackEstimate(at: clock.now()) }
        try await waitForPlayback { provider.arms.count == 1 }
        XCTAssertEqual(provider.arms[0].time, 11_400_000_000)
    }
}
