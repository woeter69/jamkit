import Foundation
import Observation

public enum LocalAudioEvent: Sendable { case pause, routeAvailable, servicesLost, restartRequired }
public enum LocalPlayerPhase: Sendable {
    case ready, preparing, playing, paused, ended, failed, restartRequired, closed
}
public enum DemoRepeatMode: String, CaseIterable, Sendable { case off, one, all }
public enum LocalPlayerProblem: Sendable { case playback, audioUnavailable }

/// One application owner, one native resource, one serialized preparation.
/// run() belongs to the view/application's task. Cancellation closes and joins
/// all work; replacing the resource always stops the predecessor first.
@Observable @MainActor
public final class LocalDemoPlayer {
    public let tracks = DemoCatalog.tracks.map(\.metadata)
    public private(set) var selectedID = DemoCatalog.tracks[0].metadata.id
    public private(set) var snapshot = AudioSnapshot()
    public private(set) var phase = LocalPlayerPhase.ready
    public private(set) var problem: LocalPlayerProblem?
    public private(set) var wantsPlayback = false
    public private(set) var savedIDs: Set<String>
    public var repeatMode = DemoRepeatMode.off
    public var shuffle = false
    @ObservationIgnored private let factory:
        (@escaping @MainActor @Sendable (LocalAudioEvent) -> Void) throws -> any LocalAudioResource
    @ObservationIgnored private let now: @Sendable () -> Int64
    @ObservationIgnored private let save: @MainActor ([String]) -> Void
    @ObservationIgnored private var resource: (any LocalAudioResource)?
    @ObservationIgnored private var operation: Task<Void, Never>?
    @ObservationIgnored private var closing: Task<Void, Never>?
    @ObservationIgnored private var resourceID: UUID?
    @ObservationIgnored private var ticket = UUID()
    @ObservationIgnored private var started = false
    @ObservationIgnored private var closed = false
    @ObservationIgnored private var foreground = true
    @ObservationIgnored private var audioAvailable = true
    @ObservationIgnored private var needsRestart = false
    @ObservationIgnored private var rememberedPosition: Int64 = 0

    public init(
        nowNanos: @escaping @Sendable () -> Int64,
        savedIDs: [String] = [], save: @escaping @MainActor ([String]) -> Void = { _ in },
        makeResource:
            @escaping (@escaping @MainActor @Sendable (LocalAudioEvent) -> Void) throws -> any LocalAudioResource
    ) {
        now = nowNanos
        factory = makeResource
        self.save = save
        self.savedIDs = Set(savedIDs).intersection(Set(DemoCatalog.tracks.map { $0.metadata.id }))
    }
    public var selected: AudioTrack { tracks.first { $0.id == selectedID } ?? tracks[0] }
    public var positionMillis: Int64 {
        snapshot.track?.id == selectedID
            ? min(selected.durationMillis, max(0, snapshot.positionMillis)) : rememberedPosition
    }
    public var canPlay: Bool { foreground && audioAvailable && !closed && !needsRestart }
    public func toggleSaved(_ id: String) {
        guard tracks.contains(where: { $0.id == id }) else { return }
        if savedIDs.contains(id) { savedIDs.remove(id) } else { savedIDs.insert(id) }
        save(savedIDs.sorted())
    }
    public func select(_ id: String, play: Bool = true) {
        guard !closed, tracks.contains(where: { $0.id == id }) else { return }
        stopOperation()
        selectedID = id
        rememberedPosition = 0
        snapshot = AudioSnapshot()
        phase = needsRestart ? .restartRequired : .ready
        if play { self.play() }
    }
    public func next() { move(1) }
    public func previous() {
        if positionMillis > 3000 { seek(to: 0) } else { move(-1) }
    }
    private func move(_ step: Int) {
        let index = tracks.firstIndex { $0.id == selectedID } ?? 0
        let choices = tracks.filter { $0.id != selectedID }
        let id = shuffle ? choices.randomElement()!.id : tracks[(index + step + tracks.count) % tracks.count].id
        select(id, play: wantsPlayback)
    }
    public func play() {
        guard canPlay else { return }
        guard !wantsPlayback else { return }
        if phase == .ended { rememberedPosition = 0 }
        wantsPlayback = true
        begin(replacing: phase == .failed)
    }
    public func pause() {
        guard !closed else { return }
        rememberedPosition = positionMillis
        stopOperation()
        phase = needsRestart ? .restartRequired : .paused
    }
    public func seek(to millis: Int64) {
        guard !closed, (0...selected.durationMillis).contains(millis) else { return }
        rememberedPosition = millis
        if let provider = resource?.provider, provider.state.track?.id == selectedID, phase != .preparing {
            do {
                try provider.seek(positionMillis: millis)
                snapshot = provider.state
            } catch { fail() }
        }
    }
    public func setForeground(_ value: Bool) {
        guard !closed, foreground != value else { return }
        foreground = value
        if !value { pause() }
    }
    public func receive(_ event: LocalAudioEvent) {
        guard !closed else { return }
        switch event {
        case .pause: pause()
        case .routeAvailable:
            let resume = wantsPlayback
            pause()
            if resume { play() }
        case .servicesLost:
            audioAvailable = false
            pause()
            problem = .audioUnavailable
        case .restartRequired:
            audioAvailable = true
            needsRestart = true
            pause()
            problem = nil
        }
    }
    /// Explicit user action after an engine/media reset. Replaces and closes
    /// the old objects before preparing the same selection and position.
    public func restartAudio() {
        guard !closed, foreground, audioAvailable else { return }
        needsRestart = false
        wantsPlayback = true
        begin(replacing: true)
    }
    private func stopOperation() {
        ticket = UUID()
        wantsPlayback = false
        operation?.cancel()
        resource?.provider.pause()
    }
    private func begin(replacing: Bool) {
        let play = wantsPlayback
        stopOperation()
        wantsPlayback = play
        let revision = ticket
        let prior = operation
        let id = selectedID
        phase = .preparing
        problem = nil
        operation = Task {
            await prior?.value
            do {
                try Task.checkCancellation()
                guard self.ticket == revision, !self.closed else { return }
                if replacing, let old = self.resource {
                    self.resource = nil
                    self.resourceID = nil
                    await old.close()
                }
                try Task.checkCancellation()
                guard self.ticket == revision, !self.closed else { return }
                if self.resource == nil {
                    let source = UUID()
                    self.resourceID = source
                    self.resource = try self.factory { [weak self] event in
                        guard let self, self.resourceID == source, !self.closed else { return }
                        self.receive(event)
                    }
                }
                guard let provider = self.resource?.provider else { return }
                if provider.state.track?.id != id
                    || ![.ready, .paused, .playing, .ended].contains(provider.state.status)
                {
                    try await provider.prepare(id)
                }
                try Task.checkCancellation()
                guard self.ticket == revision, !self.closed, self.foreground, self.wantsPlayback else { return }
                let instant = self.now()
                guard instant >= 0 else { throw DemoPCMError.invalidTrack }
                try provider.playAt(elapsedNanos: instant, positionMillis: self.rememberedPosition)
                self.snapshot = provider.state
                self.phase = self.snapshot.status == .playing ? .playing : .preparing
            } catch {
                if self.ticket == revision, !self.closed, !(error is CancellationError) { self.fail() }
            }
            if self.ticket == revision { self.operation = nil }
        }
    }
    private func fail() {
        rememberedPosition = positionMillis
        wantsPlayback = false
        resource?.provider.pause()
        phase = .failed
        problem = .playback
    }
    public func refresh() {
        guard !closed, let provider = resource?.provider else { return }
        snapshot = provider.state
        guard wantsPlayback, operation == nil else { return }
        switch snapshot.status {
        case .playing: phase = .playing
        case .failed: fail()
        case .ended:
            wantsPlayback = false
            phase = .ended
            rememberedPosition = 0
            if repeatMode == .one { play() }
            if repeatMode == .all {
                select(tracks[((tracks.firstIndex { $0.id == selectedID } ?? 0) + 1) % tracks.count].id)
            }
        default: break
        }
    }
    public func run() async {
        guard !started, !closed else { return }
        started = true
        while !closed, !Task.isCancelled {
            refresh()
            do { try await Task.sleep(for: .milliseconds(100)) } catch { break }
        }
        await close()
    }
    public func close() async {
        if let closing {
            await closing.value
            return
        }
        guard !closed else { return }
        closed = true
        stopOperation()
        resourceID = nil
        let work = operation
        let task = Task {
            await work?.value
            self.operation = nil
            let old = self.resource
            self.resource = nil
            await old?.close()
            self.phase = .closed
        }
        closing = task
        await task.value
    }
}
