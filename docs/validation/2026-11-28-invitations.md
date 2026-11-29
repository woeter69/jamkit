# Native Android invitations — 2026-11-28

## Scope and current upstream

GitHub `main` and local HEAD both remain `04af2f02595cdef076e284f04026164a442701fd`, checked through the GitHub API and local Git. The expanded worktree remains local; no new remote workflow or release was published.

This stage implements native invitation sharing and receiving from the product definition: server/code/link text, QR display, manifest routing, cold/warm activity handling, explicit authenticated confirmation, endpoint matching, expiry presentation and ended-room revocation messaging. Normal launcher behavior remains local-player-first. See [ADR 0021](../adr/0021-native-invitation-links-and-qr.md) and the [Android walkthrough](../../android/README.md#invitations).

The custom `jamkit://` URI is not a verified HTTPS App Link. No domain association, web fallback, camera permission, in-app scanner, production sign-in or credential refresh was added. Incoming links do not connect, transfer credentials, join, change active rooms or initiate playback by themselves. Existing server authorization, invite expiry and room-end checks remain authoritative.

## Checks

The parser tests cover DNS/IPv4/IPv6/IDN round trips, canonical server strings, invalid schemes/authorities/paths, user info, credentials, duplicate/unknown parameters, controls, fragments, bad encoding, oversized input and invalid host/port forms. Code-bearing object string representations redact the code.

The invitation model tests cover latest-event ownership, stale dismissal, invalid input without raw echo, exact QR decoder round trips including a maximum-length hostname/code, and four-module quiet zones. Coordinator tests require matching authenticated connection and explicit confirmation, preserve failed joins and new invitations arriving during an older join, and prevent active-room replacement. The real Go/TLS coordinator test now receives a constructed/parsed link and explicitly confirms its guest join before proceeding through shared playback control.

Host activity tests cover manifest resolution, cold and warm `ACTION_VIEW`, no connection/playback on arrival, invalid input and consumed-intent recreation. Compose tests cover one-time navigation, later tab choice, confirmation, endpoint mismatch, invalid dismissal, active-room gating, native chooser contents, expired/reconnecting/ended invitation states, rendered QR decoding and QR dismissal on connection loss.

## Rendering and diagnostics

The dark phone/1.3× font host QR render was inspected, decoded to the exact fixture URI, and retained as host evidence. Code typography was adjusted to a native monospaced small-body role so a 32-character code fits that viewport. The QR uses opaque black/white modules with integer edges, independent of theme, plus selectable code/server text and an accessibility description.

The QR wait initially failed intermittently and then repeatedly in full runs. The [first detailed diagnostic](2026-11-28-invitations-async-diagnostic.xml) shows a valid unexpired invitation, a visible dialog/spinner and idle Default dispatcher workers. Separating builds from tests, pumping/advancing the host looper, flushing snapshots and isolating test classes did not reliably resolve it. The per-class JVM isolation setting was removed. The QR render now has its own class with a fixed dark/large-text configuration for clear evidence scope.

Temporary producer instrumentation then showed encoding and assignment completing while the UI still displayed its spinner: [publication trace](2026-11-28-invitations-publication-diagnostic.xml). The continuation resumed on a Default worker under the legacy unconfined Compose test context. The [official Android migration guide](https://developer.android.com/develop/ui/compose/testing/migrate-v2) documents this legacy dispatcher behavior and the queued alternative. The pinned API supports an explicit `StandardTestDispatcher` through `effectContext`; the QR test now uses it, preserving real Default-dispatcher encoding and exact rendered-image decoding. The focused test passed with that configuration. Temporary production prints and unsuccessful looper/snapshot workarounds were removed.

No test was skipped, QR result mocked or timeout enlarged. This fixes the host test's dispatch configuration; it does not establish a native device defect or its resolution. Fresh repeated full-suite and packaging outcomes follow below. Native runtime validation remains open.

## Final evidence

Two fresh runs passed **116 tests each, zero failures/errors/skips**: 58 network tests and 58 app tests. Both network and app test outputs were explicitly cleaned before each run, and `JAMKIT_GO_FIXTURE` pointed to the current fixture. The app total includes 17 audio/controller tests, 14 coordinator tests, one real Go coordinator integration, four invitation-model/QR tests, three activity checks, nine previous room UI checks, nine invitation interaction checks and one asynchronous QR render/decoder/lifecycle check.

Commands used JDK 21, Gradle 8.13, Android SDK 36/build-tools 35.0.0, Robolectric 4.18.1 and the pinned Compose BOM 2025.08.01. No production dependency upgrade was used to change the dispatcher behavior.

```sh
# Run twice, preserving the first XML results before cleaning for the second run.
android/gradlew -p android :network:cleanTest :app:cleanTestDebugUnitTest \
  :network:test :app:testDebugUnitTest --no-daemon --console=plain
# Packaging and lint run separately from the host UI tests.
android/gradlew -p android :app:assembleDebug :app:assembleDebugAndroidTest \
  :app:lintDebug :app:assembleRelease --no-daemon --console=plain
```

The final incremental packaging/lint command passed: debug APK, test APK and minified unsigned release APK outputs are current. Lint reports **zero errors, 14 warnings** (twelve version notices, one backup extraction-rules notice and one obsolete launcher resource qualifier). No warning suppression was added. Connected instrumentation was not run.

Evidence: [first test log](2026-11-28-invitations-tests-first.txt), [repeat test log](2026-11-28-invitations-tests-repeat.txt), [packaging/lint log](2026-11-28-invitations-android-build.txt), [per-class counts and XML inventory](2026-11-28-invitations-checks.json), [APK sizes/hashes](2026-11-28-invitations-artifacts.json), [source sizes/hashes](2026-11-28-invitations-sources.json), and the [decoded dark/large-text host QR render](2026-11-28-invitations-robolectric-qr-dark-large.png). The pictured code/URI is an explicit UI fixture, not a live invitation.

The CI workflow now separates packaging/lint from tests and retains XML/lint/capture reports. Its expanded configuration has not run on GitHub. The queued dispatcher configuration passed these repeated host checks; the internal cause of the legacy/unconfined publication behavior and actual native-device behavior remain separate questions.

## Remaining gates

Native finish review disposition: **recapture**. The Impeccable Android workflow requires emulator/device captures; host bitmaps do not meet that requirement. The user has no usable device or accelerated runner. The previous software-emulator/system-app startup ANRs remain unresolved; no connected instrumentation or camera dispatch was run in this stage. Robolectric's Android window/view drawing is host rendering, not an emulator/device screenshot and not evidence of output timing.

Verify custom-scheme dispatch from real QR readers, native Back and configuration/process lifecycle, accessibility services, font/window classes and device scanning. Verified HTTPS App Links need a controlled domain and deployed association file. Production sign-in, Media3/TLS device validation, physical audio alignment, Apple clients and the MusicKit policy/capability gate remain unfinished. The backend source and protobuf wire contracts were unchanged in this stage; the preceding [room UI record](2026-11-28-room-ui.md) contains the latest full Go/database/race/vet evidence.
