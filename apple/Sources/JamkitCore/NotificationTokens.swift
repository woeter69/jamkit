import Foundation

/// Package-owned Foundation subscriptions. Locking permits defensive cleanup
/// during deinitialization without retaining a platform actor or its owner.
package final class NotificationTokens: @unchecked Sendable {
    private let center: NotificationCenter
    private let lock = NSLock()
    private var tokens: [any NSObjectProtocol] = []
    private var closed = false
    package init(center: NotificationCenter) { self.center = center }
    package func insert(_ token: any NSObjectProtocol) {
        lock.lock()
        if closed {
            lock.unlock()
            center.removeObserver(token)
        } else {
            tokens.append(token)
            lock.unlock()
        }
    }
    package func close() {
        lock.lock()
        closed = true
        let old = tokens
        tokens.removeAll()
        lock.unlock()
        for token in old { center.removeObserver(token) }
    }
    deinit { close() }
}
