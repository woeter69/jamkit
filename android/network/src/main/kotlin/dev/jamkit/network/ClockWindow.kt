package dev.jamkit.network

import appljamkit.v1.Clock.ClockReply
import kotlin.math.abs

const val CLOCK_PROBE_TIMEOUT_NANOS = 2_000_000_000L
const val CLOCK_ESTIMATE_LIFETIME_NANOS = 10_000_000_000L
private const val MAX_CLOCK_SAMPLES = 16
private const val CLOCK_DRIFT_PPM = 200L

/** Server minus local elapsed time. Uncertainty is a conservative software estimate, not output latency. */
data class ClockEstimate(
    val offsetNanos: Long,
    val roundTripNanos: Long,
    val uncertaintyNanos: Long,
    val jitterNanos: Long,
    val samples: Int,
    val computedAtNanos: Long,
    val oldestSampleNanos: Long,
) {
    fun freshAt(now: Long): Boolean = try {
        Math.subtractExact(now, oldestSampleNanos) in 0..CLOCK_ESTIMATE_LIFETIME_NANOS && now >= computedAtNanos
    } catch (_: ArithmeticException) { false }
    fun uncertaintyAt(now: Long): Long {
        require(freshAt(now)) { "Clock estimate is stale" }
        return Math.addExact(uncertaintyNanos, Math.multiplyExact(Math.subtractExact(now, computedAtNanos), CLOCK_DRIFT_PPM) / 1_000_000)
    }
    fun uncertaintyForObservation(observed: Long, now: Long): Long {
        val age = Math.subtractExact(now, observed)
        require(age >= 0) { "Observation is in the future" }
        // Include backwards extrapolation when the player frame predates the retained samples.
        return Math.addExact(uncertaintyAt(now), Math.multiplyExact(age, CLOCK_DRIFT_PPM) / 1_000_000)
    }
    fun serverTime(local: Long): Long = Math.addExact(local, offsetNanos).also { require(it >= 0) { "Invalid server elapsed time" } }
    fun localTime(server: Long): Long = Math.subtractExact(server, offsetNanos)
}

internal data class ClockProbeTicket(val id: Long, val sentNanos: Long)
internal data class ClockExchange(val t1: Long, val t2: Long, val t3: Long, val t4: Long) {
    fun measure(): Pair<Long, Long> {
        require(t2 >= 0 && t3 >= 0) { "Negative server elapsed time" }
        val local = Math.subtractExact(t4, t1)
        val server = Math.subtractExact(t3, t2)
        require(local in 0..CLOCK_PROBE_TIMEOUT_NANOS && server in 0..local) { "Invalid clock exchange" }
        val a = Math.subtractExact(t2, t1)
        val b = Math.subtractExact(t3, t4)
        return (local - server) to ((a and b) + ((a xor b) shr 1))
    }
}

/** Owned by the room receive loop under its mutex. Reset preserves the probe ID counter. */
internal class ClockWindow {
    private var epoch = ""
    private var sequence = 0L
    private var pending: ClockProbeTicket? = null
    private val samples = ArrayDeque<ClockExchange>()
    fun reset(clockId: String) { epoch = clockId; pending = null; samples.clear() }
    fun canProbe(now: Long): Boolean = pending?.let {
        val age = Math.subtractExact(now, it.sentNanos)
        require(age >= 0) { "Clock moved backwards" }
        age > CLOCK_PROBE_TIMEOUT_NANOS
    } ?: true
    fun begin(now: Long): ClockProbeTicket {
        check(epoch.isNotEmpty()) { "Clock identity required" }
        check(canProbe(now)) { "Clock probe already pending" }
        check(sequence != -1L) { "Clock probe IDs exhausted" }
        sequence++
        return ClockProbeTicket(sequence, now).also { pending = it }
    }
    fun accept(clockId: String, reply: ClockReply, received: Long): Boolean {
        require(clockId == epoch && epoch.isNotEmpty()) { "Clock identity changed" }
        val probe = pending ?: return false
        if (reply.probeId != probe.id || reply.clientSendElapsedNanos != probe.sentNanos) return false
        pending = null
        val exchange = ClockExchange(probe.sentNanos, reply.serverReceiveElapsedNanos, reply.serverSendElapsedNanos, received)
        exchange.measure()
        samples.addLast(exchange)
        if (samples.size > MAX_CLOCK_SAMPLES) samples.removeFirst()
        return true
    }
    fun freshCount(now: Long): Int = samples.count {
        val age = Math.subtractExact(now, it.t4)
        require(age >= 0) { "Clock moved backwards" }
        age <= CLOCK_ESTIMATE_LIFETIME_NANOS
    }
    fun estimate(now: Long): ClockEstimate? {
        val fresh = samples.filter {
            val age = Math.subtractExact(now, it.t4)
            require(age >= 0) { "Clock moved backwards" }
            age <= CLOCK_ESTIMATE_LIFETIME_NANOS
        }.map { sample -> val (rtt, offset) = sample.measure(); Triple(rtt, offset, sample.t4) }.sortedBy { it.first }
        if (fresh.isEmpty()) return null
        val selected = fresh.take((fresh.size + 1) / 2)
        val n = selected.size.toLong()
        val mean = Math.addExact(selected.sumOf { it.second / n }, selected.sumOf { it.second % n } / n)
        val deviation = selected.maxOf { value ->
            val delta = Math.subtractExact(value.second, mean)
            require(delta != Long.MIN_VALUE) { "Clock range exceeded" }
            abs(delta)
        }
        val oldest = selected.minOf { it.third }
        val age = Math.subtractExact(now, oldest)
        val aging = age * CLOCK_DRIFT_PPM / 1_000_000
        val uncertainty = Math.addExact(Math.addExact(selected.maxOf { it.first } / 2, deviation), aging + 1)
        return ClockEstimate(mean, selected.sumOf { it.first } / n, uncertainty, deviation, selected.size, now, oldest)
    }
}
