# Changelog

All notable changes to this project are documented in this file.

## [Unreleased] - 2026-12-26

### Fixed
- **macOS application termination deadlock** (`apple/Apps/JamkitApp.swift`): Scheduled debug capture `NSApplication.shared.terminate(nil)` on `RunLoop.main` (`inModes: [.common]`) via `MainActor.assumeIsolated` instead of calling it synchronously inside the `@MainActor` `.task` render job, preventing `DispatchQueue.main` re-entrancy deadlock with `applicationShouldTerminate(_:)` returning `.terminateLater`. Also returned `.terminateNow` when `player.phase == .closed`.
- **macOS dark-mode detail rendering** (`apple/Sources/JamkitUI/JamkitRootView.swift`, `apple/Apps/JamkitApp.swift`): Applied `.background(.background)` to the macOS detail `NavigationStack` content so dark-mode surfaces do not render white/transparent in offscreen captures, set `NSApplication.shared.appearance` and `window.appearance` for debug light/dark captures, and wrapped layout/capture in `effectiveAppearance.performAsCurrentDrawingAppearance`.
- **macOS capture timeout cleanup** (`scripts/capture-macos-app.py`, `scripts/tests/test_capture_macos_app.py`): Handled `/usr/bin/sample` timeouts inside `sample_and_stop` (1s sample, 20s timeout) so hung processes are still terminated and the original launcher timeout is not masked; added a regression unit test.

### Changed
- **Validation evidence & documentation** (`docs/validation/2026-11-30-swiftui-app.md`, `docs/adr/0034-macos-window-ownership.md`, `docs/status.md`, `docs/clients.md`, `README.md`): Recorded unified passing CI evidence at `63e8f73` across `Swift client foundation` (129 tests), `Apple SDK libraries` (159 macOS tests + macOS/iOS library builds), `Apple macOS application` (8 capture tests + light/dark/enlarged captures), and `Apple application` (3/3 UI tests on iPhone 18.5 normal/dark-large, iPad 18.5, and iPhone 26.2), and retained the corresponding reports and captures in `docs/validation/2026-12-26-swiftui-63e-*`.
