# Android demo client

Native Kotlin/Compose application with a local Media3 audio adapter and three original synthesized tracks. The first screen remains the local player and needs no account or external media. A debug-only development connection now wires the Jam screen to the real TLS room session and playback binding. The manifest includes Internet permission for this path. Production sign-in remains unconfigured; release builds keep room connection unavailable. Apple Music remains disabled. See [ADR 0020](../docs/adr/0020-android-room-ui-and-development-connection.md).

## Build

Use JDK 21, Android SDK platform 36, and SDK build tools 35.0.0. Set `JAVA_HOME` and `ANDROID_HOME` for your machine (or use Android Studio's SDK setting). The committed Gradle wrapper pins Gradle 8.13 with a distribution SHA-256 check. AGP 8.13.2, Kotlin/Compose compiler 2.2.21, Compose BOM 2025.08.01, and Media3 1.8.0 are pinned in the build files. These versions are a reproducible initial toolchain, not a claim to use the latest releases.

```sh
cd android
./gradlew :app:assembleDebug :network:test :app:testDebugUnitTest :app:lintDebug
```

The debug APK is `app/build/outputs/apk/debug/app-debug.apk`. Install it with `adb install -r app/build/outputs/apk/debug/app-debug.apk`, then launch Jamkit. For connected UI tests:

```sh
./gradlew :app:connectedDebugAndroidTest
```

Tests that require a device must be reported separately from JVM unit tests and compilation. Never infer audible alignment from a successful build, emulator run, or timer dispatch.

## Behavior and boundaries

- Listen shows the current local track, duration/position, play/pause/retry, seeking, and previous/next selection.
- Library searches the three original local demo tracks. Selecting a result starts local playback, or submits a queue addition while a room owns the player.
- Jam in debug builds supports verified development identity, create/join, queue votes and ordering, role-gated playback, host transfer/removal/end, recovery and timing details from real session state. Apple Music remains unavailable pending the integration gate.
- Audio is generated as bounded 22,050 Hz mono 16-bit PCM in private cache, at most three 30-second WAV files. Generation happens off the main thread. Temporary files are unique and removed after failure/cancellation.
- `AudioProvider` separates local media operations from UI. `Media3DemoProvider` owns ExoPlayer, audio focus/noisy-route handling, a ten-second timeout covering synthesis and Media3 preparation, cancellation checks during synthesis, position observation, seek, and a cancelable best-effort elapsed-clock start. This is not sample-accurate scheduling or measured output timing.
- ViewModel ownership survives configuration changes. Entering the background pauses playback and cancels preparation/pending starts. No background media service is implemented in this stage.
- Native Material 3 components, semantic light/dark colors, safe drawing insets, system font scaling, accessible control labels, compact bottom navigation, and an expanded navigation rail are used. Runtime/device verification is recorded separately.

Next work: production sign-in and token lifecycle/storage, device TLS/provider and Media3 lifecycle validation, media-session/background behavior, and physical-device audio measurements.

## Room audio binding

`AndroidJamPlayback` binds a joined room's `RoomSession` to `RoomPlaybackController` and a shared `AudioProvider`, using Android elapsed realtime for all timestamps. Run it once, route foreground changes through its main-dispatcher method, close it and join its job before returning provider ownership to the local player or releasing it. The ViewModel now constructs this binding through the room coordinator after verified identity and create/join. It cancels and joins local preparation before entering a room, and waits for room binding cleanup before returning the provider to the local player. Lifecycle events pause background output and require fresh room clock samples.

The controller prepares only original demo tracks, waits for current room recovery and clock quality, signals readiness, maps a server schedule to local best-effort dispatch, handles late catchup and cancellation, and reports timestamped positions. Current/fresh seek suggestions are version-fenced and rate-limited. Its deterministic JVM tests use a fake provider; APK compilation does not establish Media3 runtime behavior or audible alignment. See [ADR 0019](../docs/adr/0019-kotlin-clock-and-demo-playback-binding.md).

## Local development room connection

Use the local server setup in [development](../docs/development.md). `cmd/devcredentials` creates a five-minute Ed25519-signed app JWT and an ECDSA P-256 server leaf for `localhost`/`127.0.0.1`, signed by a separate local development CA. Issue another participant token with the same signing key when testing two clients. This utility is development token issuance, not account sign-in.

Existing development certificates from before ADR 0020 may use Ed25519 TLS and fail with Conscrypt. Generate credentials into a fresh output directory and update the server paths; the utility now rejects existing output directories. New output includes a separate `tls-ca.pem`; select that CA in the client and keep the server configured with `tls-server.pem`. JWT signing is unchanged.

1. Install the debug APK. Forward the local server port with `adb reverse tcp:7443 tcp:7443` on the attached emulator/device.
2. Copy only `.tooling/dev/tls-ca.pem` to the device's Documents folder using `adb push`; this is the public development CA certificate. Keep private keys on the development host.
3. Open **Jam → Development connection**, keep host `127.0.0.1` and port `7443`, paste the issued app token and select the public certificate through the system document picker. Check its displayed SHA-256 fingerprint against your certificate.
4. Connect, create a named room, and share its invite code with another verified participant. Add original demo tracks from Library, then use the queue play action. Leaving a room returns player ownership to the local demo.

Tokens are masked, cleared from the form after submission, retained only in session memory, and cleared when the connection closes. No token is saved in Compose restoration state or UI state. Expired sessions require a newly issued token and explicit reconnection. A selected certificate is a per-channel trust anchor; TLS 1.3 and normal hostname checks remain required. It does not install a global CA. TLS setup prefers a capable system provider and falls back to bundled Conscrypt where needed; API 26 fallback is compiled, not device-verified.

Host Compose tests render fixture states with Robolectric. Their images under `app/build/host-ui-captures` are layout evidence only. They do not establish native device rendering, Media3 output, audio alignment, or an operational production sign-in flow.

## Invitations

The host can share a code, server address and `jamkit://join/...` link, or display a QR code. Sharing stops when the server-supplied expiry passes or the room loses its Ready connection. The server remains authoritative for expiry and room-end revocation. QR generation uses pinned ZXing core 3.5.4, a four-module quiet zone and black/white modules; it needs no camera permission and adds no in-app scanner.

Opening a link displays its server and code on Jam. It does not connect, send credentials, join or play automatically. Connect explicitly to the indicated server with your own account, then choose **Join invited Jam**. A different existing connection must be disconnected first; an active Jam must be left first. Failed joins retain the invitation. The latest incoming invitation stays in memory across configuration changes and is discarded after process death or dismissal.

This is a custom URI, not a verified HTTPS Android App Link. There is no website fallback or configured domain association. Other apps can register the same scheme; actual camera/QR-reader dispatch needs device checks. No tokens or TLS trust settings are included in the link. Production sign-in remains unconfigured in release builds.

After installing the APK, a device-side routing check can be run with the actual code substituted:

```sh
adb shell 'am start -W -a android.intent.action.VIEW -d "jamkit://join/INVITE_CODE?host=127.0.0.1&port=7443" dev.jamkit.android'
```

This command was not run in the current environment because no usable Android runtime is available. Host tests cover manifest resolution, cold/warm activity delivery and recreation; a decoded host QR render is separate evidence. See [ADR 0021](../docs/adr/0021-native-invitation-links-and-qr.md).

## Network route changes

A running native room binding observes default-network replacement/loss and changed link properties through Android callbacks, using application context and a main handler. It releases that registration when the binding stops. `ACCESS_NETWORK_STATE` is a normal manifest permission; this adds no runtime permission prompt. The independent local-player flow does not run this room monitor.

A route hint cancels armed local output, fences earlier media work and clears timing samples. Fresh calibration is required before catchup. It does not send a room playback/queue mutation, change credentials/trust, or use Internet validation as a server-reachability test. LAN/loopback rooms keep the same endpoint and TLS rules. Callback bursts are bounded; missing connectivity service/registration logs a warning while normal clock sampling and transport recovery remain available.

The room-session transport still uses its existing bounded retries. A long transient outage that exhausts them pauses in `WaitingForRetry`. It is not revived by a route callback: use **Reconnect to Jam** on Listen or Jam to start one new bounded round. Snapshot, uncertain outcome and confirmed recovery floor are retained; Ready enables explicit review before another mutation. Terminal authentication, permission, missing-room and exhausted protocol failures require leaving/reconnecting as appropriate. See [ADR 0023](../docs/adr/0023-explicit-recovery-after-retry-exhaustion.md). Actual Wi-Fi/cellular/VPN, background and Media3 behavior remain device checks. See [ADR 0022](../docs/adr/0022-android-route-change-clock-invalidation.md) and the [validation record](../docs/validation/2026-11-28-route-changes.md).
