#if canImport(AVFAudio)
    import AVFAudio
    import Darwin
    import Foundation
    import JamkitCore
    import Synchronization

    private final class PlaybackCompletion: Sendable {
        let ended = Atomic(false)
    }

    private final class TemporaryDemoAudio: Sendable {
        let directory: URL
        var file: URL { directory.appendingPathComponent("demo.caf") }
        init() throws {
            directory = FileManager.default.temporaryDirectory.appendingPathComponent("jamkit-audio-\(UUID())")
            try FileManager.default.createDirectory(
                at: directory, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        }
        deinit { try? FileManager.default.removeItem(at: directory) }
    }

    /// The offline mode is internal test infrastructure. Public providers use the
    /// system output graph; neither mode claims physical output latency accuracy.
    @MainActor
    final class AVEngineDemoDriver: DemoAudioDriver {
        private let engine = AVAudioEngine()
        private let player = AVAudioPlayerNode()
        private let format: AVAudioFormat
        private let now: @Sendable () -> Int64
        private let offline: Bool
        private let diagnostics: Bool
        private var temporary: TemporaryDemoAudio?
        private var file: AVAudioFile?
        private var base: Int64 = 0
        private var active: PlaybackCompletion?
        private var ended = false
        #if os(iOS)
            private var sessionActive = false
        #endif

        var temporaryFile: URL? { temporary?.file }
        var engineIsRunning: Bool { engine.isRunning }
        init(nowNanos: @escaping @Sendable () -> Int64, offline: Bool = false, diagnostics: Bool = false) throws {
            guard let format = AVAudioFormat(standardFormatWithSampleRate: Double(DemoPCM.sampleRate), channels: 1)
            else { throw AppleDemoAudioError.engine }
            self.format = format
            self.now = nowNanos
            self.offline = offline
            self.diagnostics = diagnostics
            engine.attach(player)
            engine.connect(player, to: engine.mainMixerNode, format: format)
            if offline { try engine.enableManualRenderingMode(.offline, format: format, maximumFrameCount: 4096) }
        }
        func load(_ pcm: DemoPCM) throws {
            close()
            guard !pcm.samples.isEmpty, pcm.samples.count <= 1_323_000,
                let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(pcm.samples.count)),
                let channel = buffer.floatChannelData?[0]
            else { throw AppleDemoAudioError.engine }
            buffer.frameLength = buffer.frameCapacity
            for (index, sample) in pcm.samples.enumerated() { channel[index] = Float(sample) / 32_768 }
            let temporary = try TemporaryDemoAudio()
            do {
                let writer = try AVAudioFile(
                    forWriting: temporary.file, settings: format.settings, commonFormat: .pcmFormatFloat32,
                    interleaved: false)
                try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: temporary.file.path)
                try writer.write(from: buffer)
            }
            let file = try AVAudioFile(forReading: temporary.file, commonFormat: .pcmFormatFloat32, interleaved: false)
            guard file.length == Int64(pcm.samples.count), file.processingFormat.sampleRate == format.sampleRate,
                file.processingFormat.channelCount == 1
            else { throw AppleDemoAudioError.engine }
            self.temporary = temporary
            self.file = file
            engine.prepare()
        }
        private func trace(_ phase: String) {
            if diagnostics { FileHandle.standardError.write(Data("Audio driver: \(phase)\n".utf8)) }
        }
        func start(deadline: Int64, frame: Int64, checkedNow: Int64) throws -> Int64 {
            do {
                trace("cancel prior output")
                cancelOutput(deactivateSession: false)
                guard let file, (0...file.length).contains(frame) else { throw AppleDemoAudioError.notPrepared }
                guard checkedNow >= 0, deadline >= 0,
                    deadline <= checkedNow || deadline - checkedNow <= 30_000_000_000
                else { throw AppleDemoAudioError.timing }
                if frame == file.length {
                    cancelOutput(deactivateSession: true)
                    base = frame
                    ended = true
                    return base
                }
                #if os(iOS)
                    if !offline, !sessionActive {
                        try AVAudioSession.sharedInstance().setCategory(.playback, mode: .default)
                        try AVAudioSession.sharedInstance().setActive(true)
                        sessionActive = true
                    }
                #endif
                trace("engine start")
                if !engine.isRunning { try engine.start() }
                trace("engine started")
                let instant = now()
                guard instant >= checkedNow, checkedNow >= 0, deadline >= 0 else { throw AppleDemoAudioError.timing }
                let lateFrames = try DemoPCM.frames(nanos: max(0, instant - deadline))
                base = min(file.length, frame + lateFrames)
                if base == file.length {
                    ended = true
                    return base
                }
                let completion = PlaybackCompletion()
                active = completion
                trace("schedule segment")
                player.scheduleSegment(
                    file, startingFrame: base, frameCount: AVAudioFrameCount(file.length - base), at: nil,
                    completionCallbackType: .dataPlayedBack
                ) { _ in
                    completion.ended.store(true, ordering: .releasing)
                }
                trace("segment scheduled")
                let delay = max(0, deadline - instant)
                let when: AVAudioTime
                if offline {
                    let frames = try DemoPCM.frames(nanos: delay)
                    when = AVAudioTime(sampleTime: engine.manualRenderingSampleTime + frames, atRate: format.sampleRate)
                } else {
                    let currentHost = mach_absolute_time()
                    let ticks = AVAudioTime.hostTime(forSeconds: Double(delay) / 1_000_000_000)
                    let (host, overflow) = currentHost.addingReportingOverflow(ticks)
                    guard !overflow else { throw AppleDemoAudioError.timing }
                    when = AVAudioTime(hostTime: host)
                }
                trace("player play")
                player.play(at: when)
                trace("player armed")
                return base
            } catch {
                stop()
                throw error
            }
        }
        func observation() -> DemoAudioObservation {
            let completed: Bool
            if let active { completed = ended || active.ended.load(ordering: .acquiring) } else { completed = ended }
            var value = DemoAudioObservation(running: engine.isRunning && player.isPlaying, ended: completed)
            guard active != nil, !completed, let render = player.lastRenderTime,
                let time = player.playerTime(forNodeTime: render), time.isSampleTimeValid, time.sampleTime >= 0,
                time.sampleRate == format.sampleRate, let file
            else { return value }
            let (frame, overflow) = base.addingReportingOverflow(time.sampleTime)
            guard !overflow else { return DemoAudioObservation() }
            value.frame = min(file.length, frame)
            if render.isHostTimeValid { value.hostTime = render.hostTime }
            if value.frame == file.length { value.ended = true }
            return value
        }
        func stop() {
            cancelOutput(deactivateSession: true)
        }
        private func cancelOutput(deactivateSession: Bool) {
            active = nil  // Completion after stop cannot end a replacement schedule.
            ended = false
            player.stop()
            engine.pause()
            #if os(iOS)
                if deactivateSession, sessionActive {
                    try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
                    sessionActive = false
                }
            #endif
        }
        func close() {
            stop()
            engine.stop()
            file = nil
            temporary = nil
        }
        func renderOffline(frames: UInt32) throws -> [Float] {
            guard offline, frames > 0, frames <= 4096,
                let buffer = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: frames)
            else { throw AppleDemoAudioError.engine }
            if !engine.isRunning { try engine.start() }
            for _ in 0..<100 {
                switch try engine.renderOffline(frames, to: buffer) {
                case .success:
                    guard let channel = buffer.floatChannelData?[0] else { throw AppleDemoAudioError.engine }
                    return Array(UnsafeBufferPointer(start: channel, count: Int(buffer.frameLength)))
                case .cannotDoInCurrentContext, .insufficientDataFromInputNode:
                    Thread.sleep(forTimeInterval: 0.001)
                    continue
                case .error: throw AppleDemoAudioError.engine
                @unknown default: throw AppleDemoAudioError.engine
                }
            }
            throw AppleDemoAudioError.engine
        }
    }
#endif
