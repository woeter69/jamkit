import Foundation

public enum PlaybackEnvironmentEvent: Sendable {
    case foreground(Bool)
    case networkAvailable(Bool)
    case timingChanged
    case routeChanged
    case interruptionBegan
    case interruptionEnded
    case audioServicesLost
    case audioRestartRequired
}

public enum PlaybackEnvironmentBlocker: Sendable, Hashable {
    case inactive, networkUnavailable, interruption, audioServicesUnavailable, localResumeRequired,
        audioRestartRequired,
        closed
}

public struct PlaybackEnvironmentState: Sendable {
    public let blockers: Set<PlaybackEnvironmentBlocker>
    public let resettingClock: Bool
    public var canResume: Bool {
        blockers.contains(.localResumeRequired) && blockers.isSubset(of: [.localResumeRequired, .interruption])
    }
}

/// One environment owner per playback controller. Synchronous event intake
/// fences output immediately; a single owned task coalesces clock resets.
/// Await close() before closing/replacing its controller/provider.
@MainActor
public final class RoomPlaybackEnvironment {
    private let controller: RoomPlaybackController
    private var foreground: Bool
    private var networkAvailable = false
    private var interrupted = false
    private var audioAvailable = true
    private var restartRequired = false
    private var requiresResume = false
    private var closed = false
    private var pending = false
    private var resetting = false
    private var worker: Task<Void, Never>?

    public init(controller: RoomPlaybackController, foreground: Bool) {
        self.controller = controller
        self.foreground = foreground
        controller.holdOutput(foreground: foreground)
    }
    public var state: PlaybackEnvironmentState {
        var blockers: Set<PlaybackEnvironmentBlocker> = []
        if !foreground { blockers.insert(.inactive) }
        if !networkAvailable { blockers.insert(.networkUnavailable) }
        if interrupted { blockers.insert(.interruption) }
        if !audioAvailable { blockers.insert(.audioServicesUnavailable) }
        if requiresResume { blockers.insert(.localResumeRequired) }
        if restartRequired { blockers.insert(.audioRestartRequired) }
        if closed { blockers.insert(.closed) }
        return PlaybackEnvironmentState(blockers: blockers, resettingClock: resetting)
    }
    public func receive(_ event: PlaybackEnvironmentEvent) {
        guard !closed else { return }
        if case .foreground(let value) = event {
            controller.holdOutput(foreground: value)
        } else {
            controller.holdOutput()
        }
        switch event {
        case .foreground(let value): foreground = value
        case .networkAvailable(let value): networkAvailable = value
        case .timingChanged: break
        case .routeChanged: requiresResume = true
        case .interruptionBegan:
            interrupted = true
            requiresResume = true
        case .interruptionEnded:
            interrupted = false
            requiresResume = true
        case .audioServicesLost:
            audioAvailable = false
            requiresResume = true
        case .audioRestartRequired:
            restartRequired = true
            audioAvailable = true
            requiresResume = true
        }
        scheduleRecovery()
    }
    /// Local catchup only. An explicit action may retry native activation when
    /// the legacy interruption-ended signal was absent. The provider still owns
    /// activation success/failure. Never sends a room Play or replays a mutation.
    @discardableResult
    public func resume() -> Bool {
        guard !closed, foreground, networkAvailable, audioAvailable, !restartRequired else {
            return false
        }
        controller.holdOutput()
        requiresResume = false
        interrupted = false
        scheduleRecovery()
        return true
    }
    public func close() async {
        closed = true
        pending = false
        controller.holdOutput()
        let work = worker
        work?.cancel()
        await work?.value
        worker = nil
    }
    private var recoverable: Bool { state.blockers.isEmpty }
    private func scheduleRecovery() {
        pending = recoverable
        guard pending, worker == nil else { return }
        worker = Task { await self.drain() }
    }
    private func drain() async {
        while !closed, !Task.isCancelled, pending {
            pending = false
            guard recoverable else { break }
            resetting = true
            _ = await controller.resumeAfterEnvironmentChange()
            resetting = false
        }
        worker = nil
    }
}
