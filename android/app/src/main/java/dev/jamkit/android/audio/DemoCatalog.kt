package dev.jamkit.android.audio

interface TrackMetadata {
    val id: String
    val provider: String
    val title: String
    val durationMillis: Long
}

data class DemoTrack(override val id: String, override val title: String, override val durationMillis: Long, val notes: List<Double>) : TrackMetadata {
    override val provider: String get() = "demo"
}

object DemoCatalog {
    // Original note patterns, synthesized locally. No provider content or artwork.
    val tracks = listOf(
        DemoTrack("demo:copper-lines", "Copper lines", 30_000, listOf(261.63, 329.63, 392.00, 523.25)),
        DemoTrack("demo:blue-hour", "Blue hour", 30_000, listOf(220.00, 261.63, 329.63, 440.00)),
        DemoTrack("demo:slow-orbit", "Slow orbit", 30_000, listOf(293.66, 349.23, 440.00, 587.33)),
    )
    fun find(id: String): DemoTrack = tracks.firstOrNull { it.id == id }
        ?: throw IllegalArgumentException("Unknown demo track")
    fun search(query: String): List<DemoTrack> = tracks.filter { it.title.contains(query.trim(), ignoreCase = true) }
}
