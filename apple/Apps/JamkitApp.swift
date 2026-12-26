import Foundation
import JamkitCore
import JamkitUI
import SwiftUI

@MainActor private func makeApplicationPlayer() -> LocalDemoPlayer {
    #if DEBUG
        if ProcessInfo.processInfo.arguments.contains("--ui-testing") {
            return JamkitUITestPlayer.make(
                resetOnFirstPlay: ProcessInfo.processInfo.arguments.contains("--reset-audio"))
        }
    #endif
    return JamkitPlayerFactory.native()
}

#if os(macOS)
    import AppKit

    @main
    @MainActor final class JamkitApp: NSObject, NSApplicationDelegate, NSWindowDelegate {
        private let player = makeApplicationPlayer()
        private var window: NSWindow?
        private var quitting = false

        static func main() {
            let app = NSApplication.shared
            let delegate = JamkitApp()
            app.delegate = delegate
            _ = app.setActivationPolicy(.regular)
            withExtendedLifetime(delegate) { app.run() }
        }
        func applicationDidFinishLaunching(_ notification: Notification) {
            #if DEBUG
                let arguments = ProcessInfo.processInfo.arguments
                if arguments.contains("--ui-testing") && arguments.contains("--render") {
                    NSApplication.shared.appearance = NSAppearance(
                        named: arguments.contains("--dark") ? .darkAqua : .aqua)
                }
            #endif
            installMenu()
            let controller = NSHostingController(
                rootView: JamkitApplicationView(player: player).frame(minWidth: 700, minHeight: 560))
            controller.title = "Jamkit"
            let window = NSWindow(contentViewController: controller)
            window.identifier = NSUserInterfaceItemIdentifier("main")
            window.contentMinSize = NSSize(width: 700, height: 560)
            window.setContentSize(NSSize(width: 940, height: 760))
            window.center()
            window.setFrameAutosaveName("JamkitMainWindow")
            window.delegate = self
            #if DEBUG
                if let appearance = NSApplication.shared.appearance { window.appearance = appearance }
            #endif
            self.window = window
            showMainWindow()
            #if DEBUG
                if ProcessInfo.processInfo.arguments.contains("--render") {
                    FileHandle.standardError.write(Data("Jamkit render: created main AppKit window\n".utf8))
                }
            #endif
        }
        func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
            showMainWindow()
            return false
        }
        func windowWillClose(_ notification: Notification) { player.pause() }
        func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
            if player.phase == .closed { return .terminateNow }
            guard !quitting else { return .terminateLater }
            quitting = true
            player.pause()
            Task {
                await player.close()
                #if DEBUG
                    if ProcessInfo.processInfo.arguments.contains("--render") {
                        FileHandle.standardError.write(Data("Jamkit render: player closed\n".utf8))
                    }
                #endif
                sender.reply(toApplicationShouldTerminate: true)
            }
            return .terminateLater
        }
        @objc private func showMainWindow() {
            window?.deminiaturize(nil)
            window?.makeKeyAndOrderFront(nil)
            NSApplication.shared.activate(ignoringOtherApps: true)
        }
        private func installMenu() {
            let menu = NSMenu()
            func submenu(_ title: String) -> NSMenu {
                let item = NSMenuItem()
                item.title = title
                let child = NSMenu(title: title)
                item.submenu = child
                menu.addItem(item)
                return child
            }
            let app = submenu("Jamkit")
            app.addItem(
                withTitle: "About Jamkit", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)),
                keyEquivalent: "")
            app.addItem(.separator())
            app.addItem(withTitle: "Hide Jamkit", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
            let hideOthers = app.addItem(
                withTitle: "Hide Others", action: #selector(NSApplication.hideOtherApplications(_:)), keyEquivalent: "h"
            )
            hideOthers.keyEquivalentModifierMask = [.command, .option]
            app.addItem(
                withTitle: "Show All", action: #selector(NSApplication.unhideAllApplications(_:)), keyEquivalent: "")
            app.addItem(.separator())
            app.addItem(withTitle: "Quit Jamkit", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
            let edit = submenu("Edit")
            for (title, action, key) in [
                ("Undo", "undo:", "z"), ("Redo", "redo:", "Z"), ("Cut", "cut:", "x"), ("Copy", "copy:", "c"),
                ("Paste", "paste:", "v"), ("Select All", "selectAll:", "a"),
            ] {
                edit.addItem(withTitle: title, action: NSSelectorFromString(action), keyEquivalent: key)
            }
            let windows = submenu("Window")
            let show = windows.addItem(withTitle: "Show Jamkit", action: #selector(showMainWindow), keyEquivalent: "0")
            show.target = self
            windows.addItem(withTitle: "Close", action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")
            windows.addItem(
                withTitle: "Minimize", action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
            windows.addItem(withTitle: "Zoom", action: #selector(NSWindow.performZoom(_:)), keyEquivalent: "")
            NSApplication.shared.windowsMenu = windows
            NSApplication.shared.mainMenu = menu
        }
    }
#else
    @main
    struct JamkitApp: App {
        @State private var player = makeApplicationPlayer()
        var body: some Scene {
            WindowGroup { JamkitApplicationView(player: player) }
        }
    }
#endif

@MainActor private struct JamkitApplicationView: View {
    let player: LocalDemoPlayer
    var body: some View {
        JamkitRootView(player: player)
            #if DEBUG
                .preferredColorScheme(
                    ProcessInfo.processInfo.arguments.contains("--ui-testing")
                        && ProcessInfo.processInfo.arguments.contains("--render")
                        ? (ProcessInfo.processInfo.arguments.contains("--dark") ? .dark : .light) : nil
                )
                .transformEnvironment(\.dynamicTypeSize) { value in
                    if ProcessInfo.processInfo.arguments.contains("--ui-testing")
                        && ProcessInfo.processInfo.arguments.contains("--large-text")
                    {
                        value = .accessibility3
                    }
                }
                .task { await renderIfRequested() }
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
                    view.effectiveAppearance.performAsCurrentDrawingAppearance { view.layoutSubtreeIfNeeded() }
                    guard let bitmap = view.bitmapImageRepForCachingDisplay(in: view.bounds) else {
                        throw CocoaError(.fileWriteUnknown)
                    }
                    FileHandle.standardError.write(Data("Jamkit render: capturing native window\n".utf8))
                    view.effectiveAppearance.performAsCurrentDrawingAppearance {
                        view.cacheDisplay(in: view.bounds, to: bitmap)
                    }
                    guard let data = bitmap.representation(using: .png, properties: [:]) else {
                        throw CocoaError(.fileWriteUnknown)
                    }
                    try data.write(to: URL(fileURLWithPath: arguments[index + 1]))
                    FileHandle.standardError.write(Data("Jamkit render: capture saved\n".utf8))
                    requestTermination()
                } catch {
                    FileHandle.standardError.write(Data("Jamkit render failed: \(error)\n".utf8))
                    requestTermination()
                }
            #endif
        }
        #if os(macOS)
            private func requestTermination() {
                RunLoop.main.perform(inModes: [.common]) {
                    MainActor.assumeIsolated { NSApplication.shared.terminate(nil) }
                }
            }
        #endif
    #endif
}
