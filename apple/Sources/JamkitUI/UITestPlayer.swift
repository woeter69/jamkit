#if DEBUG && canImport(SwiftUI)
    import JamkitCore

    /// Explicit debug UI harness; never selected by a release application.
    @MainActor public enum JamkitUITestPlayer {
        public static func make(resetOnFirstPlay: Bool = false) -> LocalDemoPlayer {
            var count = 0
            return LocalDemoPlayer(
                nowNanos: { 1_000_000_000 },
                makeResource: { event in
                    count += 1
                    return SilentUIResource(reset: resetOnFirstPlay && count == 1, event: event)
                })
        }
    }
    @MainActor private final class SilentUIResource: LocalAudioResource, AudioProvider {
        var provider: any AudioProvider { self }
        var state = AudioSnapshot()
        let capabilities = AudioCapabilities(seeking: true, bestEffortDeadline: true)
        let reset: Bool
        let event: @MainActor @Sendable (LocalAudioEvent) -> Void
        init(reset: Bool, event: @escaping @MainActor @Sendable (LocalAudioEvent) -> Void) {
            self.reset = reset
            self.event = event
        }
        func search(_ query: String) -> [AudioTrack] { DemoCatalog.search(query) }
        func resolve(_ id: String) throws -> AudioTrack { try DemoCatalog.resolve(id).metadata }
        func prepare(_ id: String) async throws {
            state.track = try resolve(id)
            state.status = .ready
            if reset { event(.restartRequired) }
        }
        func playAt(elapsedNanos: Int64, positionMillis: Int64) {
            state.status = .playing
            state.positionMillis = positionMillis
        }
        func pause() { if state.status == .playing { state.status = .paused } }
        func seek(positionMillis: Int64) { state.positionMillis = positionMillis }
        func close() async { state = AudioSnapshot() }
    }
#endif
