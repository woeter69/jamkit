import Foundation
import JamkitUI
import SwiftUI

#if os(macOS)
    import AppKit
#endif

@main
struct JamkitApp: App {
    init() {
        #if DEBUG && os(macOS)
            if ProcessInfo.processInfo.arguments.contains("--render") {
                FileHandle.standardError.write(Data("Jamkit render: application initialized\n".utf8))
            }
        #endif
    }
    var body: some Scene {
        #if DEBUG && os(macOS)
            let _ = traceSceneConstruction()
        #endif
        #if os(macOS)
            Window("Jamkit", id: "main") { root.frame(minWidth: 700, minHeight: 560) }
                .defaultSize(width: 940, height: 760)
                .defaultLaunchBehavior(.presented)
        #else
            WindowGroup { root }
        #endif
    }
    #if DEBUG && os(macOS)
        private func traceSceneConstruction() {
            if ProcessInfo.processInfo.arguments.contains("--render") {
                FileHandle.standardError.write(Data("Jamkit render: constructing scenes\n".utf8))
            }
        }
    #endif
    @ViewBuilder private var root: some View {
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
