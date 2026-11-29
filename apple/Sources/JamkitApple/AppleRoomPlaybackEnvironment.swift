#if canImport(AVFAudio) && canImport(Network)
    import Foundation
    import JamkitAudio
    import JamkitCore
    import JamkitNetwork
    #if canImport(UIKit)
        import UIKit
    #elseif canImport(AppKit)
        import AppKit
    #endif

    public enum ApplePlaybackEnvironmentError: Error { case providerMismatch }

    @MainActor private final class AudioChangeReceiver {
        weak var owner: AppleRoomPlaybackEnvironment?
        func receive(_ value: AppleAudioEnvironmentChange) { owner?.audioChanged(value) }
    }

    /// One owner per controller/provider. Create before starting the controller,
    /// call start(), then await close() before closing the controller/provider.
    /// A media-server or engine reset requires a new audio owner, not reuse of
    /// orphaned native objects. This class never changes the shared room timeline.
    @MainActor
    public final class AppleRoomPlaybackEnvironment {
        private let environment: RoomPlaybackEnvironment
        private let audio: AppleAudioEnvironmentMonitor
        private let audioReceiver: AudioChangeReceiver
        private let center: NotificationCenter
        private let workspaceCenter: NotificationCenter
        private let subscriptions: NotificationTokens
        private let workspaceSubscriptions: NotificationTokens
        private let paths: NetworkPathHints
        private var pathWorker: Task<Void, Never>?
        private var started = false
        private var closed = false

        public convenience init(controller: RoomPlaybackController, provider: AppleDemoAudioProvider) throws {
            guard controller.provider === provider else { throw ApplePlaybackEnvironmentError.providerMismatch }
            #if canImport(UIKit)
                let foreground = UIApplication.shared.applicationState == .active
                let workspaceCenter = NotificationCenter.default
            #else
                let foreground = true  // Losing desktop focus is not a playback interruption.
                let workspaceCenter = NSWorkspace.shared.notificationCenter
            #endif
            try self.init(
                controller: controller, foreground: foreground, paths: NetworkPathHints(),
                center: .default, workspaceCenter: workspaceCenter,
                makeAudioMonitor: { try provider.makeEnvironmentMonitor(onChange: $0) })
        }
        init(
            controller: RoomPlaybackController, foreground: Bool, paths: NetworkPathHints,
            center: NotificationCenter, workspaceCenter: NotificationCenter,
            makeAudioMonitor: (@escaping @MainActor @Sendable (AppleAudioEnvironmentChange) -> Void) throws ->
                AppleAudioEnvironmentMonitor
        ) throws {
            let receiver = AudioChangeReceiver()
            // Complete fallible native setup before changing the controller.
            audio = try makeAudioMonitor { [weak receiver] value in receiver?.receive(value) }
            audioReceiver = receiver
            self.paths = paths
            self.center = center
            self.workspaceCenter = workspaceCenter
            subscriptions = NotificationTokens(center: center)
            workspaceSubscriptions = NotificationTokens(center: workspaceCenter)
            environment = RoomPlaybackEnvironment(controller: controller, foreground: foreground)
            receiver.owner = self
        }
        public var state: PlaybackEnvironmentState { environment.state }
        public func start() {
            guard !started, !closed else { return }
            started = true
            audio.start()
            #if canImport(UIKit)
                observe(UIApplication.willResignActiveNotification, event: .foreground(false))
                observe(UIApplication.didEnterBackgroundNotification, event: .foreground(false))
                observe(UIApplication.didBecomeActiveNotification, event: .foreground(true))
                observe(UIApplication.willTerminateNotification, event: nil)
            #elseif canImport(AppKit)
                observe(NSApplication.willTerminateNotification, event: nil)
                observeWorkspace(NSWorkspace.willSleepNotification, foreground: false)
                observeWorkspace(NSWorkspace.didWakeNotification, foreground: true)
            #endif
            let stream = paths.events
            pathWorker = Task { [weak self] in
                for await available in stream {
                    guard !Task.isCancelled else { break }
                    if let self, !self.closed { self.environment.receive(.networkAvailable(available)) }
                }
            }
            paths.start()
        }
        @discardableResult
        public func resume() -> Bool { !closed && environment.resume() }
        public func close() async {
            stop()
            await pathWorker?.value
            pathWorker = nil
            await environment.close()
        }
        private func stop() {
            guard !closed else { return }
            closed = true
            environment.receive(.foreground(false))
            audio.close()
            subscriptions.close()
            workspaceSubscriptions.close()
            paths.close()
            pathWorker?.cancel()
        }
        fileprivate func audioChanged(_ value: AppleAudioEnvironmentChange) {
            guard !closed else { return }
            if value.engineChanged || value.servicesReset { environment.receive(.audioRestartRequired) }
            if value.servicesAvailable == false { environment.receive(.audioServicesLost) }
            if let interrupted = value.interrupted {
                environment.receive(interrupted ? .interruptionBegan : .interruptionEnded)
            }
            if value.routeChanged {
                environment.receive(value.routeRequiresResume ? .routeChanged : .timingChanged)
            }
        }
        private func observe(_ name: Notification.Name, event: PlaybackEnvironmentEvent?) {
            subscriptions.insert(
                center.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                    MainActor.assumeIsolated {
                        guard let self, !self.closed else { return }
                        if let event { self.environment.receive(event) } else { self.stop() }
                    }
                })
        }
        private func observeWorkspace(_ name: Notification.Name, foreground: Bool) {
            workspaceSubscriptions.insert(
                workspaceCenter.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                    MainActor.assumeIsolated {
                        guard let self, !self.closed else { return }
                        self.environment.receive(.foreground(foreground))
                    }
                })
        }
    }
#endif
