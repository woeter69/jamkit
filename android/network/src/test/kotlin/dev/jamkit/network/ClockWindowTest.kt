package dev.jamkit.network

import appljamkit.v1.Clock.ClockReply
import org.junit.Assert.*
import org.junit.Test

class ClockWindowTest {
    private fun add(window: ClockWindow, local: Long, offset: Long = 1_000_000, rtt: Long = 2_000_000) {
        val ticket = window.begin(local)
        assertTrue(window.accept("clock", ClockReply.newBuilder().setProbeId(ticket.id).setClientSendElapsedNanos(local)
            .setServerReceiveElapsedNanos(local + offset + rtt / 2).setServerSendElapsedNanos(local + offset + rtt / 2).build(), local + rtt))
    }
    @Test fun estimatesKnownOffsetRttAndBoundedAging() {
        val window = ClockWindow(); window.reset("clock")
        repeat(5) { add(window, it * 10_000_000L) }
        val estimate = window.estimate(100_000_000)!!
        assertEquals(1_000_000L, estimate.offsetNanos); assertEquals(2_000_000L, estimate.roundTripNanos)
        assertEquals(5, window.freshCount(100_000_000)); assertEquals(3, estimate.samples)
        assertTrue(estimate.uncertaintyAt(1_000_000_000) > estimate.uncertaintyNanos)
        assertEquals(101_000_000L, estimate.serverTime(100_000_000))
        assertEquals(100_000_000L, estimate.localTime(101_000_000))
        assertFalse(estimate.freshAt(11_000_000_000)); assertNull(window.estimate(11_000_000_000))
    }
    @Test fun asymmetricNetworkDelayBiasesOffsetWithinTheRoundTripBound() {
        // True server-minus-local offset is 500; uplink is 100 and downlink is 900.
        val (rtt, offset) = ClockExchange(1000, 1600, 1620, 2020).measure()
        assertEquals(1000L, rtt); assertEquals(100L, offset)
        assertTrue(kotlin.math.abs(offset - 500) <= rtt / 2)
    }
    @Test fun selectsFasterHalfAndKeepsOnlySixteenExchanges() {
        val window = ClockWindow(); window.reset("clock")
        repeat(20) { add(window, 1_000_000_000L + it * 10_000_000, offset = if (it % 2 == 0) 1_000_000 else 50_000_000,
            rtt = if (it % 2 == 0) 2_000_000 else 8_000_000) }
        val estimate = window.estimate(1_300_000_000)!!
        assertEquals(16, window.freshCount(1_300_000_000)); assertEquals(8, estimate.samples)
        assertEquals(1_000_000L, estimate.offsetNanos); assertEquals(0L, estimate.jitterNanos)
    }
    @Test fun matchesProbeIdentityTimestampAndRejectsDuplicates() {
        val window = ClockWindow(); window.reset("clock"); val ticket = window.begin(100)
        val good = ClockReply.newBuilder().setProbeId(ticket.id).setClientSendElapsedNanos(100).setServerReceiveElapsedNanos(1000).setServerSendElapsedNanos(1010).build()
        assertFalse(window.accept("clock", good.toBuilder().setProbeId(ticket.id + 1).build(), 200))
        assertFalse(window.accept("clock", good.toBuilder().setClientSendElapsedNanos(99).build(), 200))
        assertTrue(window.accept("clock", good, 200)); assertFalse(window.accept("clock", good, 200))
        assertThrows(IllegalArgumentException::class.java) { window.accept("other", good, 200) }
    }
    @Test fun resamplingDropsSamplesAndPendingProbeButDoesNotReuseIds() {
        val window = ClockWindow(); window.reset("clock"); add(window, 1_000_000_000)
        val old = window.begin(2_000_000_000)
        window.reset("new")
        assertNull(window.estimate(2_000_000_000))
        assertTrue(window.begin(2_000_000_000).id > old.id)
    }
    @Test fun expiredPendingProbeCanBeReplacedAndLateReplyCannotConsumeReplacement() {
        val window = ClockWindow(); window.reset("clock"); val old = window.begin(0)
        assertFalse(window.canProbe(CLOCK_PROBE_TIMEOUT_NANOS))
        val next = window.begin(CLOCK_PROBE_TIMEOUT_NANOS + 1)
        assertFalse(window.accept("clock", ClockReply.newBuilder().setProbeId(old.id).build(), CLOCK_PROBE_TIMEOUT_NANOS + 2))
        assertFalse(window.canProbe(CLOCK_PROBE_TIMEOUT_NANOS + 2)); assertNotEquals(old.id, next.id)
    }
    @Test fun invalidExchangesAndArithmeticOverflowAreRejected() {
        listOf(ClockExchange(100, 1000, 999, 200), ClockExchange(100, 1000, 1200, 200),
            ClockExchange(100, -1, 0, 200), ClockExchange(100, 1000, 1001, 99),
            ClockExchange(0, 0, 0, CLOCK_PROBE_TIMEOUT_NANOS + 1)).forEach {
            assertThrows(IllegalArgumentException::class.java) { it.measure() }
        }
        assertThrows(ArithmeticException::class.java) { ClockExchange(Long.MIN_VALUE, 1, 2, Long.MAX_VALUE).measure() }
        val estimate = ClockEstimate(Long.MAX_VALUE, 0, 1, 0, 1, 0, 0)
        assertThrows(ArithmeticException::class.java) { estimate.serverTime(1) }
    }
    @Test fun uncertaintyIncludesAgeOfThePlayerObservation() {
        val estimate = ClockEstimate(0, 0, 1, 0, 3, 1_000_000_000, 1_000_000_000)
        assertEquals(100_001L, estimate.uncertaintyForObservation(500_000_000, 1_000_000_000))
        assertThrows(IllegalArgumentException::class.java) { estimate.uncertaintyForObservation(2_000_000_000, 1_000_000_000) }
    }
    @Test fun backwardLocalTimeInvalidatesSamplesAndPendingAge() {
        val window = ClockWindow(); window.reset("clock"); add(window, 1_000_000_000)
        assertThrows(IllegalArgumentException::class.java) { window.estimate(1) }
        window.begin(2_000_000_000)
        assertThrows(IllegalArgumentException::class.java) { window.canProbe(1) }
    }
}
