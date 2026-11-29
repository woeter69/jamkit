#if canImport(AVFAudio)
    import AVFAudio
    import Darwin
    import Foundation
    import JamkitCore

    public enum AppleDemoAudioError: Error, Equatable, Sendable {
        case closed, notPrepared, invalidPosition, timing, engine
    }

    struct DemoAudioObservation {
        var running = false
        var ended = false
        var frame: Int64?
        var hostTime: UInt64?
    }

    @MainActor
    protocol DemoAudioDriver: AnyObject, Sendable {
        func load(_ pcm: DemoPCM) throws
        func start(deadline: Int64, frame: Int64, checkedNow: Int64) throws -> Int64
        func observation() -> DemoAudioObservation
        func stop()
        func close()
    }

    /// Original local audio only. The caller supplies the same retained elapsed
    /// clock used by its room session/controller. Own this provider exclusively.
    /// close() cancels and joins preparation before releasing its private file.
    @MainActor
    public final class AppleDemoAudioProvider: AudioProvider {
        public let capabilities = AudioCapabilities(seeking: true, bestEffortDeadline: true)
        public private(set) var lastFailure: AppleDemoAudioError?
        private let driver: any DemoAudioDriver
        private let now: @Sendable () -> Int64
        private let hostNow: @Sendable () -> UInt64
        private let synthesize: @Sendable (DemoTrack) throws -> DemoPCM
        private var snapshot = AudioSnapshot()
        private var prepared: AudioTrack?
        private var preparation: Task<DemoPCM, any Error>?
        private var revision = UUID()
        private var armedAt: Int64?
        private var lastInstant: Int64?
        private var clockPair: (local: Int64, host: UInt64)?
        private var closed = false

        public convenience init(nowNanos: @escaping @Sendable () -> Int64) throws {
            try self.init(driver: AVEngineDemoDriver(nowNanos: nowNanos), nowNanos: nowNanos)
        }
        init(
            driver: any DemoAudioDriver, nowNanos: @escaping @Sendable () -> Int64,
            hostNow: @escaping @Sendable () -> UInt64 = { mach_absolute_time() },
            synthesize: @escaping @Sendable (DemoTrack) throws -> DemoPCM = { try DemoPCM.render($0) }
        ) {
            self.driver = driver
            self.now = nowNanos
            self.hostNow = hostNow
            self.synthesize = synthesize
        }
        public var state: AudioSnapshot {
            refresh()
            return snapshot
        }
        public func search(_ query: String) -> [AudioTrack] { DemoCatalog.search(query) }
        public func resolve(_ id: String) throws -> AudioTrack { try DemoCatalog.resolve(id).metadata }
        public func makeEnvironmentMonitor(
            onChange: @escaping @MainActor @Sendable (AppleAudioEnvironmentChange) -> Void
        ) throws -> AppleAudioEnvironmentMonitor {
            guard !closed else { throw AppleDemoAudioError.closed }
            guard let native = driver as? AVEngineDemoDriver else { throw AppleDemoAudioError.engine }
            return AppleAudioEnvironmentMonitor(
                engineObject: native.configurationNotificationObject, onChange: onChange)
        }

        // The task is created in a nonisolated context so CPU synthesis does not
        // inherit MainActor. Its handle is retained, canceled and joined on all exits.
        private nonisolated static func synthesisTask(
            _ track: DemoTrack, synthesize: @escaping @Sendable (DemoTrack) throws -> DemoPCM
        ) -> Task<DemoPCM, any Error> {
            Task { try synthesize(track) }
        }
        public func prepare(_ id: String) async throws {
            guard !closed else { throw AppleDemoAudioError.closed }
            let track = try DemoCatalog.resolve(id)
            let ticket = UUID()
            revision = ticket
            let prior = preparation
            prior?.cancel()
            pause()
            prepared = nil
            snapshot.track = track.metadata
            snapshot.status = .preparing
            snapshot.positionMillis = 0
            snapshot.observedElapsedNanos = nil
            var work: Task<DemoPCM, any Error>?
            do {
                _ = await prior?.result
                guard !closed, revision == ticket else { throw CancellationError() }
                try Task.checkCancellation()
                let task = Self.synthesisTask(track, synthesize: synthesize)
                work = task
                preparation = task
                let pcm = try await withTaskCancellationHandler {
                    try await task.value
                } onCancel: {
                    task.cancel()
                }
                try Task.checkCancellation()
                guard !closed, revision == ticket else { throw CancellationError() }
                guard pcm.track == track.metadata else { throw AppleDemoAudioError.engine }
                try driver.load(pcm)
                try Task.checkCancellation()
                preparation = nil
                prepared = track.metadata
                snapshot.status = .ready
                lastFailure = nil
            } catch {
                work?.cancel()
                _ = await work?.result
                if revision == ticket, !closed {
                    preparation = nil
                    driver.close()
                    snapshot.track = nil
                    snapshot.status = error is CancellationError ? .idle : .failed
                    snapshot.observedElapsedNanos = nil
                    lastFailure = error is CancellationError ? nil : (error as? AppleDemoAudioError) ?? .engine
                }
                throw error
            }
        }

        public func playAt(elapsedNanos deadline: Int64, positionMillis: Int64) throws {
            guard !closed else { throw AppleDemoAudioError.closed }
            guard preparation == nil, let prepared else { throw AppleDemoAudioError.notPrepared }
            guard (0...prepared.durationMillis).contains(positionMillis) else {
                throw AppleDemoAudioError.invalidPosition
            }
            do {
                let instant = try readInstant()
                clockPair = (instant, hostNow())
                guard deadline >= 0, deadline <= instant || deadline - instant <= 30_000_000_000
                else { throw AppleDemoAudioError.timing }
                let frame = positionMillis * DemoPCM.sampleRate / 1000
                let base = try driver.start(deadline: deadline, frame: frame, checkedNow: instant)
                armedAt = deadline
                snapshot.positionMillis = min(prepared.durationMillis, base * 1000 / DemoPCM.sampleRate)
                snapshot.observedElapsedNanos = nil
                snapshot.status = .ready
                lastFailure = nil
                refresh()
            } catch {
                fail((error as? AppleDemoAudioError) ?? .engine)
                throw error
            }
        }
        public func pause() {
            refresh()
            armedAt = nil
            driver.stop()  // stop(), not node.pause(): armed buffers must be unscheduled.
            if prepared != nil, snapshot.status != .ended, snapshot.status != .failed { snapshot.status = .paused }
        }
        public func seek(positionMillis: Int64) throws {
            guard !closed else { throw AppleDemoAudioError.closed }
            guard preparation == nil, let prepared else { throw AppleDemoAudioError.notPrepared }
            guard (0...prepared.durationMillis).contains(positionMillis) else {
                throw AppleDemoAudioError.invalidPosition
            }
            refresh()
            guard snapshot.status != .failed else { throw lastFailure ?? .engine }
            if let armedAt {
                try playAt(elapsedNanos: max(try readInstant(), armedAt), positionMillis: positionMillis)
            } else {
                snapshot.positionMillis = positionMillis
                snapshot.observedElapsedNanos = nil
                snapshot.status = positionMillis == prepared.durationMillis ? .ended : .paused
            }
        }
        public func close() async {
            closed = true
            revision = UUID()
            armedAt = nil
            driver.stop()
            let work = preparation
            work?.cancel()
            _ = await work?.result
            preparation = nil
            prepared = nil
            driver.close()
            snapshot = AudioSnapshot()
        }
        private func readInstant() throws -> Int64 {
            let instant = now()
            guard instant >= 0, instant >= (lastInstant ?? 0) else { throw AppleDemoAudioError.timing }
            lastInstant = instant
            return instant
        }
        private func refresh() {
            guard !closed, let deadline = armedAt, let prepared else { return }
            let observation = driver.observation()
            let host = hostNow()
            do {
                let instant = try readInstant()
                if let previous = clockPair {
                    guard host >= previous.host else { throw AppleDemoAudioError.timing }
                    let hostDelta = AVAudioTime.seconds(forHostTime: host - previous.host) * 1_000_000_000
                    guard hostDelta.isFinite, abs(Double(instant - previous.local) - hostDelta) <= 250_000_000
                    else { throw AppleDemoAudioError.timing }
                }
                clockPair = (instant, host)
                if observation.ended {
                    armedAt = nil
                    snapshot.status = .ended
                    snapshot.positionMillis = prepared.durationMillis
                    snapshot.observedElapsedNanos = nil
                    driver.stop()
                    return
                }
                snapshot.status = .ready
                snapshot.observedElapsedNanos = nil
                guard instant >= deadline else { return }
                guard observation.running else { throw AppleDemoAudioError.engine }
                guard let frame = observation.frame else {
                    guard instant - deadline < 500_000_000 else { throw AppleDemoAudioError.timing }
                    return
                }
                let maximum = prepared.durationMillis * DemoPCM.sampleRate / 1000
                guard (0...maximum).contains(frame) else { throw AppleDemoAudioError.engine }
                snapshot.positionMillis = frame * 1000 / DemoPCM.sampleRate
                snapshot.status = .ready
                snapshot.observedElapsedNanos = nil
                if let observed = observation.hostTime, observed > 0, observed <= host {
                    let nanos = AVAudioTime.seconds(forHostTime: host - observed) * 1_000_000_000
                    if nanos.isFinite, (0...500_000_000).contains(nanos), nanos <= Double(instant) {
                        snapshot.observedElapsedNanos = instant - Int64(nanos)
                        snapshot.status = .playing
                    }
                }
                if snapshot.observedElapsedNanos == nil, instant - deadline >= 500_000_000 {
                    throw AppleDemoAudioError.timing
                }
            } catch { fail((error as? AppleDemoAudioError) ?? .engine) }
        }
        private func fail(_ error: AppleDemoAudioError) {
            armedAt = nil
            driver.stop()
            snapshot.status = .failed
            snapshot.observedElapsedNanos = nil
            lastFailure = error
        }
    }
#endif
