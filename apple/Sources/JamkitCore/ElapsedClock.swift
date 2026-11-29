/// Retain one value and share its origin between room and provider code.
/// ContinuousClock advances during system sleep. -1 indicates range failure;
/// consumers must reject it as an invalid elapsed timestamp.
public struct ElapsedClock: Sendable {
    private let origin = ContinuousClock.now
    public init() {}
    public func nanos() -> Int64 {
        let components = origin.duration(to: .now).components
        let (seconds, overflow) = components.seconds.multipliedReportingOverflow(by: 1_000_000_000)
        let (total, addedOverflow) = seconds.addingReportingOverflow(components.attoseconds / 1_000_000_000)
        return overflow || addedOverflow ? -1 : total
    }
}
