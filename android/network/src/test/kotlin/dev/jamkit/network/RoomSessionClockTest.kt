@file:OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
package dev.jamkit.network

import appljamkit.v1.Clock.ClockReply
import appljamkit.v1.Events.*
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test

class RoomSessionClockTest {
    private class Peer : RoomStream {
        val sent = Channel<ClientEvent>(64)
        val replies = Channel<ServerEvent>(64)
        override fun connect(events: Flow<ClientEvent>): Flow<ServerEvent> = flow {
            coroutineScope {
                val writer = launch { events.collect { sent.send(it) } }
                try { for (reply in replies) emit(reply) } finally { writer.cancel() }
            }
        }
    }
    private suspend fun TestScope.reply(peer: Peer, probe: ClientEvent) {
        val p = probe.clockProbe
        advanceTimeBy(10); runCurrent()
        peer.replies.send(envelope().setClockReply(ClockReply.newBuilder().setProbeId(p.probeId)
            .setClientSendElapsedNanos(p.clientSendElapsedNanos).setServerReceiveElapsedNanos(p.clientSendElapsedNanos + 1_005_000_000)
            .setServerSendElapsedNanos(p.clientSendElapsedNanos + 1_005_000_000)).build()); runCurrent()
    }
    @Test fun receivesEveryMatchedProbeBeforeStateFlowConflationAndResamplesWithNewIds() = runTest {
        val peer = Peer(); val session = RoomSession(peer, "room", "host", nowNanos = { testScheduler.currentTime * 1_000_000 })
        val job = backgroundScope.launch { session.run() }; runCurrent()
        assertTrue(peer.sent.receive().hasHello())
        peer.replies.send(snapshot()); runCurrent(); assertTrue(peer.sent.tryReceive().isFailure)
        peer.replies.send(boundary()); runCurrent()
        var lastId = 0L
        repeat(5) {
            val probe = peer.sent.receive(); assertTrue(probe.hasClockProbe()); assertTrue(probe.clockProbe.probeId > lastId)
            lastId = probe.clockProbe.probeId; reply(peer, probe)
        }
        assertEquals(5, session.state.value.clockSamples); assertEquals(1_000_000_000L, session.state.value.clock!!.offsetNanos)
        val revision = session.state.value.clockRevision
        session.resampleClock(); runCurrent()
        assertNull(session.state.value.clock); assertTrue(session.state.value.clockRevision > revision)
        advanceTimeBy(25); runCurrent()
        val newProbe = peer.sent.receive(); assertTrue(newProbe.clockProbe.probeId > lastId)
        assertFalse(session.sendSignal(ClientEvent.newBuilder().setClockProbe(appljamkit.v1.Clock.ClockProbe.getDefaultInstance()).build()))
        session.close(); runCurrent(); job.join(); assertNull(session.state.value.clock)
    }
    @Test fun estimateExpiresWithoutClockRepliesEvenWhenHeartbeatsKeepTransportAlive() = runTest {
        val peer = Peer(); val session = RoomSession(peer, "room", "host", nowNanos = { testScheduler.currentTime * 1_000_000 })
        val job = backgroundScope.launch { session.run() }; runCurrent(); peer.sent.receive()
        peer.replies.send(snapshot()); peer.replies.send(boundary()); runCurrent()
        repeat(5) { reply(peer, peer.sent.receive()) }
        assertNotNull(session.state.value.clock)
        repeat(11) {
            advanceTimeBy(1_000); runCurrent()
            peer.replies.send(envelope().setHeartbeat(Heartbeat.getDefaultInstance()).build()); runCurrent()
            while (peer.sent.tryReceive().isSuccess) { /* Only the test discards responses. */ }
        }
        assertEquals(RoomConnection.Ready, session.state.value.connection); assertNull(session.state.value.clock)
        assertEquals(0, session.state.value.clockSamples)
        session.close(); runCurrent(); job.join()
    }
}
