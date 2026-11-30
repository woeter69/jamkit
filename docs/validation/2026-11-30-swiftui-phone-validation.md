# iPhone local-player checks — 2026-11-30

Source: `3fb2f6e`, Xcode 26.3, iOS simulator application and UI runner built with signing disabled. The [run/artifact metadata](2026-11-30-swiftui-3fb-ci.json) preserves both the failed job result and its successful phone suites.

| Device/runtime | Cases | Failures/skips | Report |
| --- | ---: | ---: | --- |
| iPhone 16 Pro, iOS 18.5 | 3 passed | 0/0 | [Summary](2026-11-30-phone-18-5-summary.json), [log](2026-11-30-phone-18-5-tests.txt) |
| iPhone 17 Pro, iOS 26.2 | 3 passed | 0/0 | [Summary](2026-11-30-phone-26-2-summary.json), [log](2026-11-30-phone-26-2-tests.txt) |

These cases drive silent startup, Home/background/foreground recovery, play, full-screen Now Playing, seek, pause, dismissal, next selection without autoplay, saving/library, search empty state and explicit audio reopening from Now Playing. The scoped Home and Now Playing recovery identifiers resolve the earlier ambiguous query.

All twelve exported phone captures were opened and checked. They show the native first viewport, accessible tab bar, full-screen controls, search with the keyboard visible and recovery notices before artwork. Examples: [18.5 Home](2026-11-30-phone-18-5-home.png), [26.2 Home](2026-11-30-phone-26-2-home.png), [26.2 player](2026-11-30-phone-26-2-now-playing.png), [26.2 search](2026-11-30-phone-26-2-search-empty.png). These light/normal-text captures are not complete platform or accessibility sign-off.

**Enlarged-text and iPad tests did not run.** The configuration command failed with CoreSimulator error 405: the device was Shutdown when appearance was set. The combined step stopped before either test invocation. The subsequent newest-runtime step was independent and passed; its success does not establish the skipped variants. The next workflow explicitly boots/waits before changing appearance and lets iPad run in a separate step. Missing requested summaries now fail the evidence gate.

The UI harness is silent software. These results do not establish audible output, device alignment, real route/interruption behavior, native room UI, production sign-in or MusicKit capability. macOS window launch and full native visual review remain open in the [application stage](2026-11-30-swiftui-app.md).
