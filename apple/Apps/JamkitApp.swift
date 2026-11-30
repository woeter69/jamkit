import Foundation
import JamkitUI
import SwiftUI

#if os(macOS)
    import AppKit
    import Combine

    @MainActor private final class JamkitMacDelegate: NSObject, NSApplicationDelegate, ObservableObject {
        @Published private(set) var didLaunch = false
        func applicationDidFinishLaunching(_ notification: Notification) {
            #if DEBUG
                trace("finished launch before activation")
            #endif
            let app = NSApplication.shared
            _ = app.setActivationPolicy(.regular)
            app.activate(ignoringOtherApps: true)
            didLaunch = true
            #if DEBUG
                trace("requested foreground activation")
            #endif
        }
        func applicationDidBecomeActive(_ notification: Notification) {
            #if DEBUG
                trace("became active")
            #endif
        }
        #if DEBUG
            private func trace(_ stage: String) {
                guard ProcessInfo.processInfo.arguments.contains("--render") else { return }
                let app = NSApplication.shared
                let visible = app.windows.filter(\.isVisible).count
                let message =
                    "Jamkit render: \(stage); policy \(app.activationPolicy().rawValue); windows \(app.windows.count); visible \(visible)\n"
                FileHandle.standardError.write(Data(message.utf8))
            }
        #endif
    }
#endif

@main
struct JamkitApp: App {
    #if os(macOS)
        @NSApplicationDelegateAdaptor(JamkitMacDelegate.self) private var appDelegate
        @Environment(\.openWindow) private var openWindow
    #endif
    init() {
        #if DEBUG && os(macOS)
            if ProcessInfo.processInfo.arguments.contains("--render") {
                FileHandle.standardError.write(Data("Jamkit render: application initialized\n".utf8))
            }
        #endif
    }
    var body: some Scene {
        #if DEBUG && os(macOS)
            let _ = traceConstruction("constructing scenes")
        #endif
        #if os(macOS)
            Window("Jamkit", id: "main") { root.frame(minWidth: 700, minHeight: 560) }
                .defaultSize(width: 940, height: 760)
                .defaultLaunchBehavior(.presented)
                .onChange(of: appDelegate.didLaunch, initial: true) {
                    if appDelegate.didLaunch {
                        #if DEBUG
                            traceConstruction("requesting main window")
                        #endif
                        openWindow(id: "main")
                    }
                }
        #else
            WindowGroup { root }
        #endif
    }
    #if DEBUG && os(macOS)
        private func traceConstruction(_ stage: String) {
            if ProcessInfo.processInfo.arguments.contains("--render") {
                FileHandle.standardError.write(Data("Jamkit render: \(stage)\n".utf8))
            }
        }
    #endif
    @ViewBuilder private var root: some View {
        #if DEBUG && os(macOS)
            let _ = traceConstruction("constructing root view")
        #endif
        #if DEBUG
            if ProcessInfo.processInfo.arguments.contains("--ui-testing") {
                JamkitRootView(
                    player: JamkitUITestPlayer.make(
                        resetOnFirstPlay: ProcessInfo.processInfo.arguments.contains("--reset-audio"))
                )
                .preferredColorScheme(
                    ProcessInfo.processInfo.arguments.contains("--render")
                        ? (ProcessInfo.processInfo.arguments.contains("--dark") ? .dark : .light) : nil
                )
                .transformEnvironment(\.dynamicTypeSize) { value in
                    if ProcessInfo.processInfo.arguments.contains("--large-text") { value = .accessibility3 }
                }
                .task { await renderIfRequested() }
            } else {
                JamkitRootView()
            }
        #else
            JamkitRootView()
        #endif
    }
    #if DEBUG
        @MainActor private func renderIfRequested() async {
            #if os(macOS)
                let arguments = ProcessInfo.processInfo.arguments
                guard let index = arguments.firstIndex(of: "--render"), arguments.indices.contains(index + 1) else {
                    return
                }
                do {
                    FileHandle.standardError.write(Data("Jamkit render: waiting for native window\n".utf8))
                    NSApplication.shared.activate(ignoringOtherApps: true)
                    try await Task.sleep(for: .seconds(1))
                    guard let view = NSApplication.shared.windows.first(where: { $0.isVisible })?.contentView else {
                        throw CocoaError(.fileWriteUnknown)
                    }
                    FileHandle.standardError.write(Data("Jamkit render: laying out native window\n".utf8))
                    view.layoutSubtreeIfNeeded()
                    guard let bitmap = view.bitmapImageRepForCachingDisplay(in: view.bounds) else {
                        throw CocoaError(.fileWriteUnknown)
                    }
                    FileHandle.standardError.write(Data("Jamkit render: capturing native window\n".utf8))
                    view.cacheDisplay(in: view.bounds, to: bitmap)
                    guard let data = bitmap.representation(using: .png, properties: [:]) else {
                        throw CocoaError(.fileWriteUnknown)
                    }
                    try data.write(to: URL(fileURLWithPath: arguments[index + 1]))
                    FileHandle.standardError.write(Data("Jamkit render: capture saved\n".utf8))
                    NSApplication.shared.terminate(nil)
                } catch {
                    FileHandle.standardError.write(Data("Jamkit render failed: \(error)\n".utf8))
                    NSApplication.shared.terminate(nil)
                }
            #endif
        }
    #endif
}
