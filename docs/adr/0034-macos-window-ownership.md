# ADR 0034: AppKit ownership of the macOS application window

Status: Accepted and verified on macOS CI (`63e8f73`); physical audio and interactive desktop checks remain separate.

## Context

The SwiftUI application scene repeatedly built and launched on the macOS runner without creating a window. At `fb2c494`, the delegate activates successfully with zero windows, while the scene change callback never logs its explicit window request. Application build success does not establish a usable desktop client. The iOS scene has separate passing interaction evidence.

## Decision

Use a production AppKit entry point on macOS. Retain one application delegate, one local player, and one `NSWindow` whose `NSHostingController` renders the existing SwiftUI application screens. Construct and present that window in `applicationDidFinishLaunching`. Reopen and the Window menu restore the same window. Closing pauses playback. Quit pauses immediately, awaits the player's joined resource cleanup, then replies to AppKit's termination request. Provide standard application, editing and window menus with responder-chain actions. iOS retains its SwiftUI single-scene application.

The debug capture continues to inspect the real native window. The production window owner and screens are shared with the capture path; there is no separate screenshot-only UI. Debug automation still selects a silent resource explicitly; release uses the native provider.

## Consequences

Window creation and single-player ownership are explicit and no longer depend on the previously unobserved SwiftUI scene callback. SwiftUI continues to own navigation and controls inside the hosting controller. Debug capture termination schedules `NSApplication.shared.terminate(nil)` on `RunLoop.main` so the `@MainActor` capture task exits `DispatchQueue.main` before AppKit enters its modal termination loop, allowing `applicationShouldTerminate(_:)` to await `player.close()` and reply cleanly. Native compilation, light/dark/enlarged launch captures, and joined quit cleanup passed on macOS CI at `63e8f73` ([validation record](../validation/2026-11-30-swiftui-app.md)). Physical audio, manual close/reopen ergonomics, and MusicKit remain separate work.

## Sources

Reviewed 2026-11-30: Apple's [NSHostingController](https://developer.apple.com/documentation/swiftui/nshostingcontroller), [NSWindow content controller initializer](https://developer.apple.com/documentation/appkit/nswindow/init(contentviewcontroller:)), [application event loop](https://developer.apple.com/documentation/appkit/nsapplication/run()), [reopen delegate](https://developer.apple.com/documentation/appkit/nsapplicationdelegate/applicationshouldhandlereopen(_:hasvisiblewindows:)) and [termination reply](https://developer.apple.com/documentation/appkit/nsapplicationdelegate/applicationshouldterminate(_:)).
