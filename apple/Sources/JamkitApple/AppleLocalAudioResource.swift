#if canImport(AVFAudio)
    import Foundation
    import JamkitAudio
    import JamkitCore
    #if canImport(UIKit)
        import UIKit
    #elseif canImport(AppKit)
        import AppKit
    #endif

    @MainActor private final class LocalAudioReceiver {
        var handler: (@MainActor @Sendable (LocalAudioEvent) -> Void)?
        func receive(_ change: AppleAudioEnvironmentChange) {
            if change.servicesReset || change.engineChanged { handler?(.restartRequired) }
            if change.servicesAvailable == false { handler?(.servicesLost) }
            if change.interrupted != nil { handler?(.pause) }
            if change.routeChanged { handler?(change.routeRequiresResume ? .pause : .routeAvailable) }
        }
    }
    @MainActor
    public final class AppleLocalAudioResource: LocalAudioResource {
        public var provider: any AudioProvider { audio }
        private let audio: AppleDemoAudioProvider
        private let monitor: AppleAudioEnvironmentMonitor
        private let receiver: LocalAudioReceiver
        private let subscriptions: NotificationTokens
        private let termination: NotificationTokens
        private var closed = false
        private var closing: Task<Void, Never>?
        public init(
            nowNanos: @escaping @Sendable () -> Int64, onEvent: @escaping @MainActor @Sendable (LocalAudioEvent) -> Void
        ) throws {
            let audio = try AppleDemoAudioProvider(nowNanos: nowNanos)
            let receiver = LocalAudioReceiver()
            receiver.handler = onEvent
            self.audio = audio
            self.receiver = receiver
            monitor = try audio.makeEnvironmentMonitor { [weak receiver] in receiver?.receive($0) }
            #if canImport(UIKit)
                let center = NotificationCenter.default
                let inactive = UIApplication.willResignActiveNotification
            #else
                let center = NSWorkspace.shared.notificationCenter
                let inactive = NSWorkspace.willSleepNotification
            #endif
            subscriptions = NotificationTokens(center: center)
            subscriptions.insert(
                center.addObserver(forName: inactive, object: nil, queue: .main) { [weak receiver] _ in
                    MainActor.assumeIsolated { receiver?.handler?(.pause) }
                })
            termination = NotificationTokens(center: .default)
            #if canImport(UIKit)
                let ending = UIApplication.willTerminateNotification
            #else
                let ending = NSApplication.willTerminateNotification
            #endif
            termination.insert(
                NotificationCenter.default.addObserver(forName: ending, object: nil, queue: .main) {
                    [weak receiver] _ in
                    MainActor.assumeIsolated { receiver?.handler?(.pause) }
                })
            monitor.start()
        }
        public func close() async {
            if let closing {
                await closing.value
                return
            }
            guard !closed else { return }
            closed = true
            receiver.handler = nil
            monitor.close()
            subscriptions.close()
            termination.close()
            let task = Task { await audio.close() }
            closing = task
            await task.value
        }
    }
#endif
