#if canImport(AVFAudio)
    import AVFAudio
    import Foundation
    import JamkitCore

    /// A bounded batch preserves the last interruption state and sticky unsafe
    /// transitions even when several native notifications precede delivery.
    public struct AppleAudioEnvironmentChange: Sendable {
        public internal(set) var engineChanged = false
        public internal(set) var routeChanged = false
        public internal(set) var routeRequiresResume = false
        public internal(set) var interrupted: Bool?
        public internal(set) var servicesAvailable: Bool?
        public internal(set) var servicesReset = false
    }
    enum AudioEnvironmentSignal: Sendable {
        case engine
        case route(requiresResume: Bool)
        case interruption(Bool)
        case servicesLost, servicesReset
    }
    final class AudioEnvironmentMailbox: @unchecked Sendable {
        private let lock = NSLock()
        private var changes = AppleAudioEnvironmentChange()
        private var pending = false
        private var closed = false
        private let handler: @MainActor @Sendable (AppleAudioEnvironmentChange) -> Void
        init(handler: @escaping @MainActor @Sendable (AppleAudioEnvironmentChange) -> Void) { self.handler = handler }
        func offer(_ signal: AudioEnvironmentSignal) {
            lock.lock()
            guard !closed else {
                lock.unlock()
                return
            }
            switch signal {
            case .engine: changes.engineChanged = true
            case .route(let requiresResume):
                changes.routeChanged = true
                changes.routeRequiresResume = changes.routeRequiresResume || requiresResume
            case .interruption(let value): changes.interrupted = value
            case .servicesLost: changes.servicesAvailable = false
            case .servicesReset:
                changes.servicesAvailable = true
                changes.servicesReset = true
            }
            let schedule = !pending
            pending = true
            lock.unlock()
            if schedule { DispatchQueue.main.async { [weak self] in self?.deliver() } }
        }
        @MainActor private func deliver() {
            lock.lock()
            guard !closed else {
                lock.unlock()
                return
            }
            let value = changes
            changes = AppleAudioEnvironmentChange()
            pending = false
            lock.unlock()
            handler(value)
        }
        func close() {
            lock.lock()
            closed = true
            changes = AppleAudioEnvironmentChange()
            lock.unlock()
        }
    }

    /// Single use. Native callbacks hand off asynchronously without waiting for
    /// MainActor. They never stop/deallocate an engine on its posting queue.
    @MainActor
    public final class AppleAudioEnvironmentMonitor {
        private let center: NotificationCenter
        private let subscriptions: NotificationTokens
        private var engineObject: AnyObject?
        private let handler: @MainActor @Sendable (AppleAudioEnvironmentChange) -> Void
        private var mailbox: AudioEnvironmentMailbox?
        private var started = false
        private var closed = false
        init(
            engineObject: AnyObject, center: NotificationCenter = .default,
            onChange: @escaping @MainActor @Sendable (AppleAudioEnvironmentChange) -> Void
        ) {
            self.engineObject = engineObject
            self.center = center
            subscriptions = NotificationTokens(center: center)
            handler = onChange
        }
        public func start() {
            guard !started, !closed, let engineObject else { return }
            started = true
            let mailbox = AudioEnvironmentMailbox { [weak self] value in
                guard let self, !self.closed else { return }
                self.handler(value)
            }
            self.mailbox = mailbox
            observe(.AVAudioEngineConfigurationChange, object: engineObject) { _ in .engine }
            #if os(iOS)
                // AVAudioSession is process-wide. Accept unscoped system
                // notifications too; only engine notifications use identity.
                observe(AVAudioSession.interruptionNotification, object: nil) { notification in
                    let raw = (notification.userInfo?[AVAudioSessionInterruptionTypeKey] as? NSNumber)?.uintValue
                    switch raw.flatMap(AVAudioSession.InterruptionType.init(rawValue:)) {
                    case .ended?: return .interruption(false)
                    default: return .interruption(true)  // Unknown/malformed input remains stopped.
                    }
                }
                observe(AVAudioSession.routeChangeNotification, object: nil) { notification in
                    let raw = (notification.userInfo?[AVAudioSessionRouteChangeReasonKey] as? NSNumber)?.uintValue
                    switch raw.flatMap(AVAudioSession.RouteChangeReason.init(rawValue:)) {
                    case .categoryChange?: return nil  // The provider owns its fixed playback category.
                    case .newDeviceAvailable?: return .route(requiresResume: false)
                    default: return .route(requiresResume: true)
                    }
                }
                observe(AVAudioSession.mediaServicesWereLostNotification, object: nil) { _ in .servicesLost }
                observe(AVAudioSession.mediaServicesWereResetNotification, object: nil) { _ in .servicesReset }
            #endif
        }
        private func observe(
            _ name: Notification.Name, object: AnyObject?,
            decode: @escaping @Sendable (Notification) -> AudioEnvironmentSignal?
        ) {
            guard let mailbox else { return }
            subscriptions.insert(
                center.addObserver(forName: name, object: object, queue: nil) { [weak mailbox] value in
                    if let signal = decode(value) { mailbox?.offer(signal) }
                })
        }
        public func close() {
            closed = true
            mailbox?.close()
            subscriptions.close()
            engineObject = nil
        }
    }
#endif
