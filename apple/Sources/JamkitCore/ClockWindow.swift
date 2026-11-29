import JamkitProtocol

public enum ClockWindowError: Error, Equatable, Sendable {
    case identity, probe, range, stale
}

public enum ClockLimits {
    public static let probeTimeoutNanos: Int64 = 2_000_000_000
    public static let estimateLifetimeNanos: Int64 = 10_000_000_000
    public static let maximumSamples = 16
    // Experimental oscillator allowance, not a measurement of device output.
    static let driftPPM: Int64 = 200
}

private func clockAdd(_ a: Int64, _ b: Int64) throws -> Int64 {
    let (value, overflow) = a.addingReportingOverflow(b)
    guard !overflow else { throw ClockWindowError.range }
    return value
}
private func clockSubtract(_ a: Int64, _ b: Int64) throws -> Int64 {
    let (value, overflow) = a.subtractingReportingOverflow(b)
    guard !overflow else { throw ClockWindowError.range }
    return value
}
private func clockAging(_ age: Int64) throws -> Int64 {
    guard age >= 0 else { throw ClockWindowError.stale }
    let (value, overflow) = age.multipliedReportingOverflow(by: ClockLimits.driftPPM)
    guard !overflow else { throw ClockWindowError.range }
    return value / 1_000_000
}

/// Server minus local elapsed time. Values describe software exchanges, not
/// audio output latency. Recheck freshness and uncertainty when using a copy.
public struct ClockEstimate: Sendable, Equatable {
    public let offsetNanos, roundTripNanos, uncertaintyNanos, jitterNanos: Int64
    public let samples: Int
    public let computedAtNanos, oldestSampleNanos: Int64

    public func fresh(at now: Int64) -> Bool {
        guard now >= computedAtNanos, let age = try? clockSubtract(now, oldestSampleNanos) else { return false }
        return (0...ClockLimits.estimateLifetimeNanos).contains(age)
    }
    public func uncertainty(at now: Int64) throws -> Int64 {
        guard fresh(at: now) else { throw ClockWindowError.stale }
        return try clockAdd(uncertaintyNanos, clockAging(clockSubtract(now, computedAtNanos)))
    }
    public func uncertainty(forObservation observed: Int64, at now: Int64) throws -> Int64 {
        // Also cover backwards extrapolation when a provider frame predates
        // the selected exchanges. Future observations are invalid.
        try clockAdd(uncertainty(at: now), clockAging(clockSubtract(now, observed)))
    }
    public func serverTime(local: Int64) throws -> Int64 {
        let value = try clockAdd(local, offsetNanos)
        guard value >= 0 else { throw ClockWindowError.range }
        return value
    }
    public func localTime(server: Int64) throws -> Int64 { try clockSubtract(server, offsetNanos) }
}

public struct ClockProbeTicket: Sendable, Equatable {
    public let id: UInt64
    public let sentNanos: Int64
}

struct ClockExchange: Sendable {
    let t1, t2, t3, t4: Int64
    func measure() throws -> (rtt: Int64, offset: Int64) {
        guard t1 >= 0, t2 >= 0, t3 >= 0, t4 >= 0 else { throw ClockWindowError.probe }
        let local = try clockSubtract(t4, t1)
        let server = try clockSubtract(t3, t2)
        guard (0...ClockLimits.probeTimeoutNanos).contains(local), (0...local).contains(server)
        else { throw ClockWindowError.probe }
        let a = try clockSubtract(t2, t1)
        let b = try clockSubtract(t3, t4)
        // Overflow-free signed midpoint, rounded down. The estimate includes
        // one nanosecond of quantization uncertainty.
        return (local - server, (a & b) + ((a ^ b) >> 1))
    }
}

/// Value owned by one receive loop. Reset clears samples and the pending
/// probe, while preserving IDs so late replies cannot match a new probe.
public struct ClockWindow: Sendable {
    private var epoch = ""
    private var sequence: UInt64 = 0
    private var pending: ClockProbeTicket?
    private var exchanges: [ClockExchange] = []
    public init() {}

    public mutating func reset(clockID: String) {
        epoch = clockID
        pending = nil
        exchanges.removeAll(keepingCapacity: true)
    }
    public func canProbe(at now: Int64) throws -> Bool {
        guard now >= 0 else { throw ClockWindowError.probe }
        guard let pending else { return true }
        let age = try clockSubtract(now, pending.sentNanos)
        guard age >= 0 else { throw ClockWindowError.probe }
        return age > ClockLimits.probeTimeoutNanos
    }
    public mutating func begin(at now: Int64) throws -> ClockProbeTicket {
        guard !epoch.isEmpty else { throw ClockWindowError.identity }
        guard try canProbe(at: now) else { throw ClockWindowError.probe }
        guard sequence != .max else { throw ClockWindowError.range }
        sequence += 1
        let ticket = ClockProbeTicket(id: sequence, sentNanos: now)
        pending = ticket
        return ticket
    }
    /// Unknown/duplicate replies leave a newer pending probe untouched.
    /// A matched but malformed reply consumes its pending probe and throws.
    @discardableResult
    public mutating func accept(clockID: String, reply: Appljamkit_V1_ClockReply, received: Int64) throws -> Bool {
        guard clockID == epoch, !epoch.isEmpty else { throw ClockWindowError.identity }
        guard let ticket = pending, ticket.id == reply.probeID, ticket.sentNanos == reply.clientSendElapsedNanos
        else { return false }
        pending = nil
        let exchange = ClockExchange(
            t1: ticket.sentNanos, t2: reply.serverReceiveElapsedNanos,
            t3: reply.serverSendElapsedNanos, t4: received)
        _ = try exchange.measure()
        exchanges.append(exchange)
        if exchanges.count > ClockLimits.maximumSamples { exchanges.removeFirst() }
        return true
    }
    private func freshExchanges(at now: Int64) throws -> [ClockExchange] {
        try exchanges.filter {
            let age = try clockSubtract(now, $0.t4)
            guard age >= 0 else { throw ClockWindowError.probe }
            return age <= ClockLimits.estimateLifetimeNanos
        }
    }
    public func freshCount(at now: Int64) throws -> Int { try freshExchanges(at: now).count }
    public func estimate(at now: Int64) throws -> ClockEstimate? {
        let values = try freshExchanges(at: now).map { exchange in
            let measurement = try exchange.measure()
            return (rtt: measurement.rtt, offset: measurement.offset, received: exchange.t4)
        }.sorted { $0.rtt < $1.rtt }
        guard !values.isEmpty else { return nil }
        let selected = values.prefix((values.count + 1) / 2)
        let n = Int64(selected.count)
        var quotients: Int64 = 0
        var remainders: Int64 = 0
        var sumRTT: Int64 = 0
        for value in selected {
            quotients = try clockAdd(quotients, value.offset / n)
            remainders = try clockAdd(remainders, value.offset % n)
            sumRTT = try clockAdd(sumRTT, value.rtt)
        }
        let mean = try clockAdd(quotients, remainders / n)
        var deviation: Int64 = 0
        for value in selected {
            let delta = try clockSubtract(value.offset, mean)
            guard delta != .min else { throw ClockWindowError.range }
            deviation = max(deviation, abs(delta))
        }
        let oldest = selected.map(\.received).min()!
        let maxRTT = selected.map(\.rtt).max()!
        let uncertainty = try clockAdd(
            clockAdd(maxRTT / 2, deviation), clockAdd(clockAging(clockSubtract(now, oldest)), 1))
        return ClockEstimate(
            offsetNanos: mean, roundTripNanos: sumRTT / n, uncertaintyNanos: uncertainty,
            jitterNanos: deviation, samples: selected.count, computedAtNanos: now, oldestSampleNanos: oldest)
    }
}
