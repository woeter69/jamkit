import JamkitProtocol

public enum PlaybackTimelineError: Error { case invalid }

public enum PlaybackTimeline {
    /// Compute from the authoritative reference, preserving a resumed base
    /// position. Before a scheduled start, no progress is added.
    public static func position(
        _ playback: Appljamkit_V1_PlaybackState, serverNow: Int64, durationMillis: Int64
    ) throws -> Int64 {
        guard serverNow >= 0, playback.referenceServerElapsedNanos >= 0,
            (1...86_400_000).contains(durationMillis), (0...durationMillis).contains(playback.positionMillis)
        else { throw PlaybackTimelineError.invalid }
        let progresses = playback.status == .playing || playback.status == .scheduled
        let elapsed =
            progresses && serverNow > playback.referenceServerElapsedNanos
            ? (serverNow - playback.referenceServerElapsedNanos) / 1_000_000 : 0
        let (position, overflow) = playback.positionMillis.addingReportingOverflow(elapsed)
        guard !overflow else { throw PlaybackTimelineError.invalid }
        return min(durationMillis, position)
    }
}
