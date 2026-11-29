package dev.jamkit.android.audio

import java.io.OutputStream
import kotlin.math.PI
import kotlin.math.min
import kotlin.math.sin

/** Bounded mono PCM generation, independent of Android and media player state. */
object WaveAudio {
    const val sampleRate = 22_050
    fun write(track: DemoTrack, output: OutputStream, checkActive: () -> Unit = {}) {
        require(track.durationMillis in 1..60_000 && track.notes.isNotEmpty())
        require(track.notes.all { it.isFinite() && it in 20.0..8_000.0 })
        checkActive()
        val samples = track.durationMillis * sampleRate / 1000
        val dataBytes = samples * 2
        fun ascii(value: String) { output.write(value.toByteArray(Charsets.US_ASCII)) }
        fun little(value: Long, bytes: Int) { repeat(bytes) { output.write((value shr (8 * it)).toInt() and 255) } }
        ascii("RIFF"); little(36 + dataBytes, 4); ascii("WAVEfmt "); little(16, 4)
        little(1, 2); little(1, 2); little(sampleRate.toLong(), 4); little(sampleRate * 2L, 4)
        little(2, 2); little(16, 2); ascii("data"); little(dataBytes, 4)
        val chunk = ByteArray(4096)
        var used = 0
        for (i in 0 until samples) {
            val t = i.toDouble() / sampleRate
            val beat = t % 0.75
            val note = track.notes[((t / 0.75).toInt()) % track.notes.size]
            val envelope = min(1.0, min(t / 0.08, (samples - 1 - i).toDouble() / (sampleRate * 0.08))).coerceAtLeast(0.0)
            val pulse = 0.5 + 0.5 * sin(PI * beat / 0.75)
            val signal = (0.13 * sin(2 * PI * note * t) + 0.06 * sin(2 * PI * note / 2 * t)) * pulse * envelope
            val value = (signal * Short.MAX_VALUE).toInt()
            chunk[used++] = value.toByte(); chunk[used++] = (value shr 8).toByte()
            if (used == chunk.size) { checkActive(); output.write(chunk); used = 0 }
        }
        output.write(chunk, 0, used)
    }
}
