# Swift client foundation

This Swift package provides generated shared contracts and ordered room-state validation for native Apple clients. It currently has six libraries:

- `JamkitProtocol`: SwiftProtobuf messages and gRPC Swift 2 client declarations for the root schemas, plus the shared 64 KiB message bound.
- `JamkitNetwork`: a scoped TLS 1.3 POSIX transport, per-call memory credentials, bounded protobuf codecs and typed room/library RPC wrappers, plus an actor-owned room session with bounded retry, command outcomes, managed clock sampling and a demo playback controller.
- `JamkitCore`: a value-type room replica with transactional validation, explicit recovery completion, unsigned sequence/version checks, clock/session fencing, playback bounds, generation handling, command stamping, a bounded event decoder, a bounded elapsed-clock estimator, an injectable elapsed clock, playback timeline math and a main-actor audio-provider contract.
- `JamkitAudio`: an Apple-only original demo-audio provider using AVAudioEngine, with portable PCM generation in core. See the [audio stage record](../docs/validation/2026-11-29-apple-audio.md) for completed SDK/render checks.
- `JamkitApple`: native application/audio/default-network event ownership around the room playback controller. See the [environment stage record](../docs/validation/2026-11-30-apple-environment.md) for verified checks and remaining platform gates.

- `JamkitUI`: native SwiftUI local demo navigation, a persistent player, full-screen iOS Now Playing, search and saved demos. `JamkitCore.LocalDemoPlayer` serializes local audio ownership and reopening. See the [application stage](../docs/validation/2026-11-30-swiftui-app.md) for verification scope.

The package declares iOS 18 and macOS 15 minimums to match gRPC Swift 2. Deployment declarations are separate from platform validation; the [publication record](../docs/validation/2026-11-29-publish.md) tracks verified CI results. The [Xcode project](Apps/README.md) supplies iOS and macOS local application targets. Its compilation, simulator interaction and capture checks are tracked separately in the [application stage](../docs/validation/2026-11-30-swiftui-app.md). Native room UI, an Apple networking adapter, Keychain and MusicKit remain unfinished. Device audio output and lifecycle transitions remain unverified.

## Generate and test

Install Swift 6.2 or newer, the Go toolchain declared in `backend/go.mod`, and Buf 1.75.0. Run from the repository root:

```sh
make proto-swift
make test-swift
```

The generator script builds the pinned SwiftProtobuf and gRPC generators from package dependencies. It accepts Buf from `PATH` or `.tooling/bin/buf`, then generates public messages and client declarations using `buf.gen.swift.yaml`. Commit `Package.resolved` and generated sources together. Do not edit generated files by hand.

The test script builds a bounded Go binary-wire fixture, an ephemeral loopback Go TLS server and the actual standalone server/credential utility before running XCTest. It sets `JAMKIT_SWIFT_FIXTURE` and `JAMKIT_SWIFT_NETWORK_FIXTURE`, plus standalone server/utility paths, so binary and real TLS cases actually run. Direct `swift test --package-path apple` skips those cases when the fixture variable is absent. The stdio fixture verifies protobuf bytes and unknown-field retention. Separate real TLS checks cover identity, room recovery/commands, credentials, trust, protocol/size limits and cancellation. The scripts keep Swift caches/configuration under ignored `.tooling/` paths. Go caches honor existing environment settings, falling back to `.tooling/` in the test script.

`RoomReplica` represents one connection attempt and is owned by `RoomSession`. Its `apply` returns false for duplicate shared events; private replies never advance the shared cursor. An invalid event leaves the value unchanged. Command stamping requires a complete recovery and a room that has not ended. `RoomSession` creates a fresh replica on reconnect and reconciles confirmed-command floors and uncertain outcomes before admitting new mutations.

## Validation boundary

The [Linux foundation record](../docs/validation/2026-11-29-swift-foundation.md) lists toolchains, checks and remaining work. On this Arch-based development host, the official Ubuntu toolchain uses local compatibility libraries and `JAMKIT_SWIFT_BUILD_SYSTEM=native`; this is a host workaround for linker environment propagation, not an Apple platform check. The native backend is deprecated in Swift 6.4. CI uses the official Swift Ubuntu container and its default backend; a separate macOS 15/Xcode 26.3 job checks Apple SDK library builds. See the publication record for the exact tested revisions, reports and remaining gates.

Native UI, system audio/lifecycle behavior, secure credential storage, native Apple networking integration, iOS application builds and device audio measurements remain required. The [audio stage record](../docs/validation/2026-11-29-apple-audio.md) separates AVAudioEngine offline checks and iOS library cross-compilation from those application/device gates. Distributed Apple Music playback stays behind the [policy and capability gate](../docs/musickit-limitations.md).


## Network ownership and errors

Use `withJamRPCClient` to own one channel inside an async scope. It closes and joins connections when the closure exits or is canceled. Normal system roots are the default; an explicitly selected `TrustedServerCertificate` changes only that scoped channel and still checks the DNS name or peer IP. There is no plaintext or authority override API. The current implementation uses the POSIX NIO transport; upstream recommends Transport Services on Apple, which still needs a native adapter and platform validation.

`MemoryAccessTokens` is an actor with replacement and clearing. A new RPC reads the current token; an existing stream retains its original metadata and server-side expiry. Credential sources must return promptly from memory; sign-in, refresh and Keychain integration belong outside this lookup. Neither production sign-in nor token issuance is implemented here.

Unary timeouts are positive and at most ten seconds. Raw streams run inside caller-owned tasks; `RoomSession` supplies heartbeat/watchdog and control recovery. Both payload directions are capped at 64 KiB, with explicit serializer bounds and unary preflight. The pinned runtime reports oversized inbound frames as `Internal`; serialization failure during an active stream can also surface through a transport error. Treat interrupted mutations as potentially uncertain. No retry/hedging execution policy is configured. See [ADR 0027](../docs/adr/0027-swift-tls-transport.md) and the [TLS validation record](../docs/validation/2026-11-29-swift-transport.md).

The local development utility now writes `tls-ca.pem` for client trust and `tls-server.pem` for the server certificate. Generate into a fresh directory and select the CA; the utility discards the CA private key after signing. A Swift test uses these actual utility outputs with the standalone server, including its clock and admission interceptors.


## Room-session ownership

Create and join explicitly, verify the participant identity, then keep the RPC client scope alive while awaiting `RoomSession.run()` in an owner task. Await `close()` to stop/join work; the session is single use. Observe `updates()` for the latest state (at most eight observers). Ready means snapshot recovery is complete. Managed clock sampling runs independently of observers; the demo playback controller independently enforces timing quality before output.

`submit` admits one pending mutation. A confirmed command waits for shared catchup before another command can start. Unknown outcomes become Uncertain across disconnects, remain blocked after recovery and require `acknowledgeUncertain(requestID:)` following inspection. Nothing is replayed. Exhausted transient retries park until an explicit `retryConnection()` admits a new bounded round. Authentication, permission, missing-room and exhausted integrity recovery remain terminal. `latestPrivateEvent` is diagnostic rather than a lossless stream for timing logic. See [ADR 0028](../docs/adr/0028-swift-room-session.md) and the [session record](../docs/validation/2026-11-29-swift-session.md).

## Managed clock samples

`RoomSessionConfig.clockSampling` defaults to true. The actor collects five fresh matched exchanges after recovery and samples roughly once per second afterward, using a window of at most sixteen exchanges. It publishes `clock`, `clockSamples` and `clockRevision`; view collectors can skip updates without losing samples. Probe timeout is two seconds, sample lifetime ten seconds, and uncertainty includes an experimental 200 ppm aging allowance. These are software assumptions, not measured device accuracy.

Ready permits control commands independently of timing. A non-nil estimate can have fewer than five fresh exchanges. A future provider must require sufficient samples and suitable uncertainty, recheck `fresh(at:)`/`uncertainty(at:)` at use, and share the session's injected `nowNanos` origin for observations and deadlines. The default session clock is private and cannot be compared directly to a separately created clock origin. `resampleClock()` invalidates timing after route/lifecycle changes; reconnect, failure, close and room end also clear published estimates. Native lifecycle and route adapters remain to be implemented.

Raw clock probes through `sendSignal` are refused while managed sampling is enabled. `clockSampling: false` permits diagnostic raw probes and produces no estimate. See [ADR 0029](../docs/adr/0029-swift-clock-sampling.md) and the [clock validation record](../docs/validation/2026-11-29-swift-clock.md).

## Portable demo playback binding

`RoomPlaybackController` exclusively owns an `AudioProvider` on the main actor while `run()` executes. Retain one `ElapsedClock` and pass the same `nowNanos: { clock.nanos() }` closure to the session, controller and provider. Await controller `close()` and its runner before reusing the provider; session/RPC ownership remains with the caller.

Only resolved `demo` tracks with matching known durations (or legacy duration zero) and seeking/deadline capabilities are supported. Cancellation-cooperative preparation precedes readiness. The controller requires five fresh samples and aged uncertainty at most 50 ms by default, converts future deadlines, catches up late snapshots with resumed positions, stops output on recovery/clock loss, and consumes timestamped drift advice. Software polling and provider deadlines are best effort.

Call `setForeground`, `networkChanged` or `resume` from a future native lifecycle/route adapter. These pause output before awaiting resampling and fence old clock revisions. The controller does not register native callbacks; the application injects its audio provider. A provider must never start during preparation and must synchronously cancel armed output on `pause()`. Preparation timeouts depend on cancellation cooperation. See [ADR 0030](../docs/adr/0030-swift-demo-playback-binding.md) and the [binding validation record](../docs/validation/2026-11-29-swift-playback.md).

`AppleDemoAudioProvider(nowNanos:)` uses the same three original tracks as Android. Share the retained elapsed clock with the session/controller; preparation creates one bounded private temporary CAF file and never starts output. Pause unschedules starts; await provider `close()` after its controller has joined. Render observations are software positions, not audible/DAC measurements. Live device output and system lifecycle/route handling remain unverified. [ADR 0031](../docs/adr/0031-apple-demo-audio-provider.md) records bounds, ownership and validation requirements.

## Native playback environment

Construct `AppleRoomPlaybackEnvironment(controller:provider:)` with the same exclusively owned `AppleDemoAudioProvider` before running the controller, then call `start()`. It holds output until an initial default-network hint and fresh calibration. iOS app inactivity and macOS system sleep stop output; ordinary macOS focus loss does not. Headphone removal and interruptions require explicit local `resume()`. That method requests recalibration/activation and never issues a shared room Play command. Native activation failure remains a playback failure, not permission to emit audio.

Read `state.blockers` for inactive/network/interruption/local-resume/service states. Engine configuration changes or media-server resets set `audioRestartRequired`: the application owner must close and recreate the audio environment/controller/provider, preserving any local pause intent. The active control session and its uncertain commands must not be discarded as part of an ordinary audio rebuild. A separate exhausted clock-revision failure requires replacing the control session with explicit review of uncertain command outcomes.

On normal teardown, await environment `close()`, controller `close()` and its runner, then provider `close()`. The caller still owns the room session/RPC scope. The environment joins its path intake and serialized reset work; native audio callbacks hand off without waiting for MainActor. No background media capability or SwiftUI owner is supplied by these libraries. [ADR 0032](../docs/adr/0032-apple-playback-environment.md) records event policy, bounded ownership and the application/device validation gates.
