#if canImport(SwiftUI) && canImport(AVFAudio)
    import Foundation
    import JamkitApple
    import JamkitCore
    import SwiftUI

    public enum JamkitPlayerFactory {
        @MainActor public static func native(defaults: UserDefaults = .standard) -> LocalDemoPlayer {
            let clock = ElapsedClock()
            return LocalDemoPlayer(
                nowNanos: { clock.nanos() }, savedIDs: defaults.stringArray(forKey: "saved-demo-ids") ?? [],
                save: { defaults.set($0, forKey: "saved-demo-ids") },
                makeResource: { try AppleLocalAudioResource(nowNanos: { clock.nanos() }, onEvent: $0) })
        }
    }
    private enum Destination: String, CaseIterable, Identifiable {
        case home = "Home"
        case browse = "Browse"
        case search = "Search"
        case library = "Library"
        case jam = "Jam"
        var id: String { rawValue }
        var symbol: String {
            switch self {
            case .home: "house"
            case .browse: "square.grid.2x2"
            case .search: "magnifyingglass"
            case .library: "music.note.list"
            case .jam: "person.2"
            }
        }
    }
    @MainActor
    public struct JamkitRootView: View {
        @State private var player: LocalDemoPlayer
        @State private var destination = Destination.home
        @State private var nowPlaying = false
        @State private var query = ""
        @Environment(\.scenePhase) private var scenePhase
        @Environment(\.dynamicTypeSize) private var dynamicTypeSize
        public init(player: LocalDemoPlayer? = nil) {
            _player = State(initialValue: player ?? JamkitPlayerFactory.native())
        }
        public var body: some View {
            shell
                .tint(Color("Accent", bundle: .module))
                #if os(macOS)
                    .safeAreaInset(edge: .bottom, spacing: 0) { miniPlayer }
                #endif
                #if os(macOS)
                    .sheet(isPresented: $nowPlaying) { NowPlayingView(player: player) }
                #else
                    .fullScreenCover(isPresented: $nowPlaying) { NowPlayingView(player: player) }
                #endif
                .task { await player.run() }
                .onChange(of: scenePhase) { _, value in
                    #if os(iOS)
                        player.setForeground(value == .active)
                    #endif
                }
        }
        @ViewBuilder private var shell: some View {
            #if os(macOS)
                NavigationSplitView {
                    List(
                        Destination.allCases,
                        selection: Binding<Destination?>(
                            get: { destination }, set: { if let value = $0 { destination = value } })
                    ) { item in
                        Label(item.rawValue, systemImage: item.symbol).tag(item)
                    }
                    .navigationTitle("Jamkit")
                    .navigationSplitViewColumnWidth(min: 160, ideal: 190)
                } detail: {
                    NavigationStack { content.navigationTitle(destination.rawValue).background(.background) }
                }
            #else
                TabView(selection: $destination) {
                    ForEach(Destination.allCases) { item in
                        NavigationStack { screen(item).navigationTitle(item.rawValue) }
                            .safeAreaInset(edge: .bottom, spacing: 0) { miniPlayer }
                            .tabItem { Label(item.rawValue, systemImage: item.symbol) }.tag(item)
                    }
                }
                .tabViewStyle(.sidebarAdaptable)
            #endif
        }
        private var content: some View { screen(destination) }
        @ViewBuilder private func screen(_ item: Destination) -> some View {
            switch item {
            case .home:
                ScrollView {
                    VStack(alignment: .leading, spacing: 28) {
                        PlayerNotice(player: player, restartID: "home.audio.restart")
                        VStack(alignment: .leading, spacing: 16) {
                            if !dynamicTypeSize.isAccessibilitySize {
                                DemoArtwork(trackID: player.selectedID).aspectRatio(1, contentMode: .fit)
                                    .frame(maxWidth: 260).frame(maxWidth: .infinity)
                            }
                            VStack(alignment: .leading, spacing: 4) {
                                Text(player.selected.title).font(.title2.bold())
                                Text("Jamkit · Original demo").foregroundStyle(.secondary)
                            }
                            HStack {
                                Button(action: togglePlayback) {
                                    Label(
                                        player.wantsPlayback ? "Pause demo" : "Play demo",
                                        systemImage: player.wantsPlayback ? "pause.fill" : "play.fill"
                                    )
                                    .frame(minHeight: 36)
                                }
                                .buttonStyle(.borderedProminent)
                                .foregroundStyle(Color("AccentInk", bundle: .module))
                                .disabled(!player.canPlay && !player.wantsPlayback)
                                .accessibilityIdentifier("home.play")
                                Spacer()
                                saveButton(player.selected)
                            }
                        }
                        VStack(alignment: .leading, spacing: 8) {
                            Text("Original demos").font(.title2.bold())
                            Text("Three short selections, ready to play on this device.").foregroundStyle(.secondary)
                            ForEach(player.tracks, id: \.id) { track in trackRow(track) }
                        }
                        Text("Local demo playback pauses when the app leaves the foreground on iPhone and iPad.")
                            .font(.footnote).foregroundStyle(.secondary)
                    }.padding(20).frame(maxWidth: 640).frame(maxWidth: .infinity)
                }
            case .browse:
                List {
                    Section("Original demos") { ForEach(player.tracks, id: \.id) { trackRow($0) } }
                    Section {
                        Text("Apple Music is not connected in this build. These selections are original Jamkit audio.")
                            .foregroundStyle(.secondary)
                    }
                }
            case .search:
                Group {
                    let matches = DemoCatalog.search(query)
                    if matches.isEmpty {
                        ContentUnavailableView.search(text: query)
                    } else {
                        List(matches, id: \.id) { trackRow($0) }
                    }
                }
                #if os(iOS)
                    .searchable(
                        text: $query, placement: .navigationBarDrawer(displayMode: .always),
                        prompt: "Search original demos")
                #else
                    .searchable(text: $query, prompt: "Search original demos")
                #endif
            case .library:
                let saved = player.tracks.filter { player.savedIDs.contains($0.id) }
                if saved.isEmpty {
                    ContentUnavailableView(
                        "Your saved demos", systemImage: "heart",
                        description: Text("Save a demo with its heart button to find it here."))
                } else {
                    List(saved, id: \.id) { trackRow($0) }
                }
            case .jam:
                ContentUnavailableView {
                    Label("Listen together", systemImage: "person.2")
                } description: {
                    Text(
                        "Room sign-in is not configured in this build. You can listen to the original demos without an account."
                    )
                }
            }
        }
        private func trackRow(_ track: AudioTrack) -> some View {
            HStack(spacing: 12) {
                Button {
                    player.select(track.id)
                } label: {
                    HStack(spacing: 12) {
                        DemoArtwork(trackID: track.id).frame(width: 48, height: 48)
                        VStack(alignment: .leading, spacing: 3) {
                            Text(track.title).font(.headline).foregroundStyle(.primary)
                            Text("Jamkit · 0:30").font(.subheadline).foregroundStyle(.secondary)
                        }
                        Spacer(minLength: 4)
                        if player.selectedID == track.id, player.wantsPlayback {
                            Image(systemName: "speaker.wave.2.fill")
                        }
                    }.contentShape(Rectangle())
                }.buttonStyle(.plain).accessibilityLabel("Play \(track.title)")
                saveButton(track)
            }.padding(.vertical, 6)
        }
        private func saveButton(_ track: AudioTrack) -> some View {
            Button {
                player.toggleSaved(track.id)
            } label: {
                Image(systemName: player.savedIDs.contains(track.id) ? "heart.fill" : "heart").frame(
                    minWidth: 44, minHeight: 44)
            }
            .buttonStyle(.borderless)
            .accessibilityLabel(player.savedIDs.contains(track.id) ? "Unsave \(track.title)" : "Save \(track.title)")
        }
        private var miniPlayer: some View {
            VStack(spacing: 0) {
                Divider()
                HStack(spacing: 10) {
                    Button {
                        nowPlaying = true
                    } label: {
                        HStack(spacing: 10) {
                            DemoArtwork(trackID: player.selectedID).frame(width: 44, height: 44)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(player.selected.title).font(.headline).lineLimit(1)
                                Text(player.phase.accessibleTitle).font(.caption).foregroundStyle(.secondary).lineLimit(
                                    1)
                            }
                            Spacer(minLength: 0)
                        }.contentShape(Rectangle())
                    }.buttonStyle(.plain).accessibilityLabel("Now Playing, \(player.selected.title)")
                        .accessibilityValue(player.phase.accessibleTitle)
                        .accessibilityIdentifier("mini.open")
                    Button(action: togglePlayback) {
                        Image(systemName: player.wantsPlayback ? "pause.fill" : "play.fill").frame(
                            width: 44, height: 44)
                    }
                    .buttonStyle(.borderless).disabled(!player.canPlay && !player.wantsPlayback)
                    .accessibilityLabel(player.wantsPlayback ? "Pause" : "Play").accessibilityIdentifier("mini.play")
                    .keyboardShortcut(.space, modifiers: [])
                    Button {
                        player.next()
                    } label: {
                        Image(systemName: "forward.end.fill").frame(width: 44, height: 44)
                    }
                    .buttonStyle(.borderless).accessibilityLabel("Next demo")
                }.padding(.horizontal, 16).padding(.vertical, 8)
            }.background(.bar)
        }
        private func togglePlayback() { if player.wantsPlayback { player.pause() } else { player.play() } }
    }

    @MainActor private struct PlayerNotice: View {
        let player: LocalDemoPlayer
        let restartID: String
        var body: some View {
            if player.phase == .restartRequired {
                VStack(alignment: .leading, spacing: 8) {
                    Label("Audio needs to restart", systemImage: "speaker.slash").font(.headline)
                    Text("The audio system changed. Restart audio to continue this demo.")
                    Button("Restart audio") { player.restartAudio() }.buttonStyle(.bordered).accessibilityIdentifier(
                        restartID)
                }.accessibilityElement(children: .contain)
            } else if let problem = player.problem {
                VStack(alignment: .leading, spacing: 8) {
                    Text(problem == .audioUnavailable ? "Audio is temporarily unavailable" : "This demo couldn’t play")
                        .font(.headline)
                    if problem == .audioUnavailable {
                        Text("Playback is paused while the audio system recovers.")
                    } else {
                        Button("Try again") { player.play() }.buttonStyle(.bordered)
                    }
                }
            } else if player.phase == .preparing {
                HStack {
                    ProgressView().controlSize(.small)
                    Text("Preparing \(player.selected.title)…")
                }.accessibilityElement(children: .combine)
            }
        }
    }
    @MainActor private struct NowPlayingView: View {
        @Bindable var player: LocalDemoPlayer
        @Environment(\.dismiss) private var dismiss
        @Environment(\.dynamicTypeSize) private var dynamicTypeSize
        @State private var seekValue = 0.0
        @State private var seeking = false
        var body: some View {
            NavigationStack {
                ScrollView {
                    VStack(alignment: .leading, spacing: 24) {
                        PlayerNotice(player: player, restartID: "now.audio.restart")
                        if !dynamicTypeSize.isAccessibilitySize {
                            DemoArtwork(trackID: player.selectedID).aspectRatio(1, contentMode: .fit).frame(
                                maxWidth: 340
                            )
                            .frame(maxWidth: .infinity)
                        }
                        VStack(alignment: .leading, spacing: 5) {
                            Text(player.selected.title).font(.title.bold())
                            Text("Jamkit · Original demo").foregroundStyle(.secondary)
                        }
                        VStack(spacing: 6) {
                            Slider(
                                value: Binding(
                                    get: { seeking ? seekValue : Double(player.positionMillis) / 1000 },
                                    set: {
                                        seekValue = $0
                                        if !seeking { player.seek(to: Int64(($0 * 1000).rounded())) }
                                    }), in: 0...Double(player.selected.durationMillis) / 1000, step: 0.1
                            ) { editing in
                                seeking = editing
                                if editing {
                                    seekValue = Double(player.positionMillis) / 1000
                                } else {
                                    player.seek(to: Int64(seekValue * 1000))
                                }
                            }.disabled(!player.canPlay || player.phase == .preparing || player.phase == .failed)
                                .accessibilityLabel("Playback position")
                                .accessibilityValue(
                                    "\(Self.time(player.positionMillis)) of \(Self.time(player.selected.durationMillis))"
                                )
                                .accessibilityIdentifier("now.seek")
                            HStack {
                                Text(Self.time(player.positionMillis))
                                Spacer()
                                Text(Self.time(player.selected.durationMillis))
                            }.font(.caption.monospacedDigit()).foregroundStyle(.secondary)
                        }
                        HStack(spacing: 24) {
                            Spacer(minLength: 0)
                            Button {
                                player.previous()
                            } label: {
                                Image(systemName: "backward.end.fill").frame(minWidth: 44, minHeight: 44)
                            }.accessibilityLabel("Previous demo")
                            Button {
                                if player.wantsPlayback { player.pause() } else { player.play() }
                            } label: {
                                Image(systemName: player.wantsPlayback ? "pause.fill" : "play.fill").font(.largeTitle)
                                    .frame(minWidth: 64, minHeight: 64)
                            }.accessibilityLabel(player.wantsPlayback ? "Pause" : "Play").accessibilityIdentifier(
                                "now.play"
                            )
                            .disabled(!player.canPlay && !player.wantsPlayback)
                            Button {
                                player.next()
                            } label: {
                                Image(systemName: "forward.end.fill").frame(minWidth: 44, minHeight: 44)
                            }.accessibilityLabel("Next demo")
                            Spacer(minLength: 0)
                        }.buttonStyle(.borderless)
                        playbackOptionsLayout {
                            Toggle(isOn: $player.shuffle) { Label("Shuffle", systemImage: "shuffle") }.toggleStyle(
                                .button)
                            if !dynamicTypeSize.isAccessibilitySize { Spacer() }
                            Menu {
                                Picker("Repeat", selection: $player.repeatMode) {
                                    Text("Off").tag(DemoRepeatMode.off)
                                    Text("This demo").tag(DemoRepeatMode.one)
                                    Text("All demos").tag(DemoRepeatMode.all)
                                }
                            } label: {
                                Label(
                                    player.repeatMode == .off
                                        ? "Repeat off" : player.repeatMode == .one ? "Repeat demo" : "Repeat all",
                                    systemImage: player.repeatMode == .one ? "repeat.1" : "repeat")
                            }
                        }.controlSize(.large)
                    }.padding(24).frame(maxWidth: 540).frame(maxWidth: .infinity)
                }
                .navigationTitle("Now Playing")
                .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            }
            .tint(Color("Accent", bundle: .module))
            #if os(macOS)
                .frame(minWidth: 420, minHeight: 620)
            #endif
        }
        private var playbackOptionsLayout: AnyLayout {
            dynamicTypeSize.isAccessibilitySize
                ? AnyLayout(VStackLayout(alignment: .leading, spacing: 12))
                : AnyLayout(HStackLayout())
        }
        private static func time(_ millis: Int64) -> String {
            String(format: "%d:%02d", Int(millis / 60_000), Int(millis / 1000 % 60))
        }
    }
    private struct DemoArtwork: View {
        let trackID: String
        var body: some View {
            Canvas { context, size in
                let blue = trackID == "demo:blue-hour"
                let orbit = trackID == "demo:slow-orbit"
                let background =
                    blue
                    ? Color(red: 0.15, green: 0.23, blue: 0.40)
                    : orbit ? Color(red: 0.23, green: 0.34, blue: 0.28) : Color(red: 0.52, green: 0.24, blue: 0.18)
                context.fill(Path(CGRect(origin: .zero, size: size)), with: .color(background))
                for row in 0..<3 {
                    let y = size.height * (0.35 + CGFloat(row) * 0.15)
                    var wave = Path()
                    wave.move(to: CGPoint(x: size.width * 0.17, y: y))
                    wave.addCurve(
                        to: CGPoint(x: size.width * 0.83, y: y),
                        control1: CGPoint(x: size.width * 0.40, y: y - size.height * 0.29),
                        control2: CGPoint(x: size.width * 0.62, y: y + size.height * 0.29))
                    context.stroke(
                        wave, with: .color(.white.opacity(0.82)),
                        style: StrokeStyle(lineWidth: max(2, size.width * 0.025), lineCap: .round))
                }
            }.clipShape(RoundedRectangle(cornerRadius: 16)).accessibilityHidden(true)
        }
    }
    extension LocalPlayerPhase {
        fileprivate var accessibleTitle: String {
            switch self {
            case .ready: "Ready to play"
            case .preparing: "Preparing"
            case .playing: "Playing on this device"
            case .paused: "Paused"
            case .ended: "Finished"
            case .failed: "Playback stopped"
            case .restartRequired: "Restart audio to continue"
            case .closed: "Player closed"
            }
        }
    }
#endif
