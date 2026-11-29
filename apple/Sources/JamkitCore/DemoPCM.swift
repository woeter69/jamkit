import Foundation

public enum DemoPCMError: Error, Equatable, Sendable { case invalidTrack, unknownTrack }

public struct DemoTrack: Sendable, Equatable {
    public let metadata: AudioTrack
    public let notes: [Double]
    public init(metadata: AudioTrack, notes: [Double]) {
        self.metadata = metadata
        self.notes = notes
    }
}

/// Original note patterns shared with Android. No provider content is used.
public enum DemoCatalog {
    public static let tracks: [DemoTrack] = [
        .init(
            metadata: .init(id: "demo:copper-lines", title: "Copper lines", artist: "Jamkit", durationMillis: 30_000),
            notes: [261.63, 329.63, 392.00, 523.25]),
        .init(
            metadata: .init(id: "demo:blue-hour", title: "Blue hour", artist: "Jamkit", durationMillis: 30_000),
            notes: [220.00, 261.63, 329.63, 440.00]),
        .init(
            metadata: .init(id: "demo:slow-orbit", title: "Slow orbit", artist: "Jamkit", durationMillis: 30_000),
            notes: [293.66, 349.23, 440.00, 587.33]),
    ]
    public static func resolve(_ id: String) throws -> DemoTrack {
        guard let track = tracks.first(where: { $0.metadata.id == id }) else { throw DemoPCMError.unknownTrack }
        return track
    }
    public static func search(_ query: String) -> [AudioTrack] {
        let query = query.trimmingCharacters(in: .whitespacesAndNewlines)
        return tracks.map(\.metadata).filter {
            query.isEmpty || $0.title.range(of: query, options: .caseInsensitive) != nil
        }
    }
}

/// Bounded mono signed 16-bit PCM. A caller must run synthesis off its UI actor.
/// Libm rounding may differ by a least significant bit across platforms.
public struct DemoPCM: Sendable {
    public static let sampleRate: Int64 = 22_050
    public let track: AudioTrack
    public let samples: [Int16]

    public static func render(
        _ selection: DemoTrack, checkCancellation: () throws -> Void = { try Task.checkCancellation() }
    ) throws -> DemoPCM {
        let track = selection.metadata
        guard track.provider == "demo", track.id.hasPrefix("demo:"),
            (1...60_000).contains(track.durationMillis), (1...32).contains(selection.notes.count),
            selection.notes.allSatisfy({ $0.isFinite && (20...8000).contains($0) })
        else { throw DemoPCMError.invalidTrack }
        try checkCancellation()
        let count = Int(track.durationMillis * sampleRate / 1000)
        var samples = [Int16](repeating: 0, count: count)
        for index in 0..<count {
            if index % 2048 == 0 { try checkCancellation() }
            let t = Double(index) / Double(sampleRate)
            let beat = t.truncatingRemainder(dividingBy: 0.75)
            let note = selection.notes[Int(t / 0.75) % selection.notes.count]
            let envelope = max(0, min(1, min(t / 0.08, Double(count - 1 - index) / (Double(sampleRate) * 0.08))))
            let pulse = 0.5 + 0.5 * sin(Double.pi * beat / 0.75)
            let signal =
                (0.13 * sin(2 * Double.pi * note * t) + 0.06 * sin(2 * Double.pi * note / 2 * t))
                * pulse * envelope
            samples[index] = Int16(signal * Double(Int16.max))
        }
        try checkCancellation()
        return DemoPCM(track: track, samples: samples)
    }

    /// Conversion splits seconds/remainder so any nonnegative elapsed Int64
    /// nanoseconds can be converted without overflowing intermediate products.
    public static func frames(nanos: Int64) throws -> Int64 {
        guard nanos >= 0 else { throw DemoPCMError.invalidTrack }
        return nanos / 1_000_000_000 * sampleRate + nanos % 1_000_000_000 * sampleRate / 1_000_000_000
    }
}
