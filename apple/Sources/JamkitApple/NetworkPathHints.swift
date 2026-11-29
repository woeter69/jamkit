#if canImport(Network)
    import Foundation
    import Network

    /// NWPath equality is evaluated on its callback queue. Conflation retains a
    /// changed-path hint even if availability returns to its previous value.
    final class NetworkPathHints: @unchecked Sendable {
        let events: AsyncStream<Bool>
        private let continuation: AsyncStream<Bool>.Continuation
        private let monitor = NWPathMonitor()
        private let queue = DispatchQueue(label: "app.jamkit.default-network")
        private let lock = NSLock()
        private var previous: NWPath?
        private var started = false
        private var closed = false
        private let observesSystem: Bool
        init(observesSystem: Bool = true) {
            self.observesSystem = observesSystem
            (events, continuation) = AsyncStream<Bool>.makeStream(bufferingPolicy: .bufferingNewest(1))
        }
        func start() {
            lock.lock()
            guard !started, !closed else {
                lock.unlock()
                return
            }
            started = true
            if observesSystem {
                monitor.pathUpdateHandler = { [weak self] path in self?.receive(path) }
                monitor.start(queue: queue)
            }
            lock.unlock()
        }
        private func receive(_ path: NWPath) {
            lock.lock()
            guard !closed, previous != path else {
                lock.unlock()
                return
            }
            previous = path
            continuation.yield(path.status == .satisfied)
            lock.unlock()
        }
        // Synthetic hints exercise ownership/conflation without changing a
        // runner's network. Production callbacks always go through receive.
        func offerForTesting(_ available: Bool) {
            lock.lock()
            if !closed, !observesSystem { continuation.yield(available) }
            lock.unlock()
        }
        func close() {
            lock.lock()
            guard !closed else {
                lock.unlock()
                return
            }
            closed = true
            previous = nil
            lock.unlock()
            monitor.cancel()
            continuation.finish()
        }
        deinit { close() }
    }
#endif
