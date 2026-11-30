/// Metadata for independently resolved local demo audio.
public struct AudioTrack: Sendable, Equatable {
    public let id, title, artist, provider: String
    public let durationMillis: Int64
    public init(id: String, title: String, artist: String, provider: String = "demo", durationMillis: Int64) {
        self.id = id
        self.title = title
        self.artist = artist
        self.provider = provider
        self.durationMillis = durationMillis
    }
}

public struct AudioCapabilities: Sendable, Equatable {
    public let seeking, bestEffortDeadline: Bool
    public init(seeking: Bool, bestEffortDeadline: Bool) {
        self.seeking = seeking
        self.bestEffortDeadline = bestEffortDeadline
    }
}
public enum AudioStatus: Sendable { case idle, preparing, ready, playing, paused, ended, failed }
public struct AudioSnapshot: Sendable {
    public var track: AudioTrack?
    public var status: AudioStatus = .idle
    public var positionMillis: Int64 = 0
    public var observedElapsedNanos: Int64?
    public init() {}
}

/// Exclusively owned on the main actor while a room controller runs. Prepare
/// must cooperate with cancellation and never start output. pause() must cancel
/// every armed start synchronously. Observations and playAt use the same elapsed
/// clock origin as the room session/controller. Deadline dispatch is best effort.
@MainActor
public protocol AudioProvider: AnyObject, Sendable {
    var state: AudioSnapshot { get }
    var capabilities: AudioCapabilities { get }
    func search(_ query: String) -> [AudioTrack]
    func resolve(_ id: String) throws -> AudioTrack
    func prepare(_ id: String) async throws
    func playAt(elapsedNanos: Int64, positionMillis: Int64) throws
    func pause()
    func seek(positionMillis: Int64) throws
}

/// Local application ownership includes native subscriptions and async cleanup.
@MainActor
public protocol LocalAudioResource: AnyObject, Sendable {
    var provider: any AudioProvider { get }
    func close() async
}
