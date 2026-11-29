package dev.jamkit.android.audio

import java.io.ByteArrayOutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import org.junit.Assert.*
import org.junit.Test

class WaveAudioTest {
    @Test fun pcmHeaderSizeAndAmplitudeAreBounded() {
        val track = DemoTrack("demo:test", "Test", 501, listOf(220.0, 330.0))
        val output = ByteArrayOutputStream()
        WaveAudio.write(track, output)
        val bytes = output.toByteArray()
        val header = ByteBuffer.wrap(bytes).order(ByteOrder.LITTLE_ENDIAN)
        val samples = track.durationMillis * WaveAudio.sampleRate / 1000
        assertEquals(44 + samples * 2, bytes.size.toLong())
        assertEquals("RIFF", String(bytes, 0, 4, Charsets.US_ASCII))
        assertEquals(bytes.size - 8, header.getInt(4))
        assertEquals("WAVE", String(bytes, 8, 4, Charsets.US_ASCII))
        assertEquals(1, header.getShort(20).toInt())
        assertEquals(1, header.getShort(22).toInt())
        assertEquals(WaveAudio.sampleRate, header.getInt(24))
        assertEquals(16, header.getShort(34).toInt())
        assertEquals(samples * 2, header.getInt(40).toLong())
        val pcm = ByteBuffer.wrap(bytes, 44, bytes.size - 44).order(ByteOrder.LITTLE_ENDIAN).asShortBuffer()
        val values = ShortArray(pcm.remaining()).also { pcm.get(it) }
        assertEquals(0, values.first().toInt())
        assertEquals(0, values.last().toInt())
        assertTrue(values.any { it != 0.toShort() })
        assertTrue(values.all { kotlin.math.abs(it.toInt()) <= 6226 })
    }
    @Test fun synthesisIsDeterministic() {
        fun render() = ByteArrayOutputStream().also { WaveAudio.write(DemoCatalog.tracks.first().copy(durationMillis = 100), it) }.toByteArray()
        assertArrayEquals(render(), render())
    }
    @Test fun rejectsInvalidOrUnboundedAudio() {
        for (track in listOf(
            DemoTrack("test", "Test", 0, listOf(220.0)),
            DemoTrack("test", "Test", 60_001, listOf(220.0)),
            DemoTrack("test", "Test", 100, emptyList()),
            DemoTrack("test", "Test", 100, listOf(Double.NaN)),
            DemoTrack("test", "Test", 100, listOf(20_000.0)),
        )) assertThrows(IllegalArgumentException::class.java) { WaveAudio.write(track, ByteArrayOutputStream()) }
    }
    @Test fun catalogSearchResolveAndDurationsAgree() {
        assertEquals(3, DemoCatalog.tracks.map { it.id }.distinct().size)
        assertEquals("Blue hour", DemoCatalog.search(" BLUE ").single().title)
        assertTrue(DemoCatalog.search("missing").isEmpty())
        DemoCatalog.tracks.forEach { assertEquals(it, DemoCatalog.find(it.id)); assertTrue(it.durationMillis <= 60_000) }
        assertThrows(IllegalArgumentException::class.java) { DemoCatalog.find("../outside") }
    }
    @Test fun cancelledGenerationStopsAtAChunkBoundary() {
        val output = ByteArrayOutputStream()
        var checks = 0
        assertThrows(java.util.concurrent.CancellationException::class.java) {
            WaveAudio.write(DemoCatalog.tracks.first(), output) {
                checks++
                if (checks == 2) throw java.util.concurrent.CancellationException("cancelled")
            }
        }
        assertEquals(2, checks)
        assertTrue(output.size() <= 44 + 4096)
    }

}
