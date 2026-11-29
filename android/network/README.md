# Kotlin gRPC transport

`protocol` generates Java lite messages/descriptors and Kotlin coroutine stubs directly from the root `protocol/` tree. `network` provides typed room/library calls and a cancelable duplex Flow. The Android app compiles both modules. The `RoomSession` control model adds validated snapshot recovery, heartbeat/deadline handling, bounded reconnect, an immutable StateFlow replica, and correlated command outcomes. The Android debug Jam screen now connects it through the development coordinator; production sign-in remains unconfigured.

`JamRpcClient.open(ServerEndpoint(host, port), tokens)` creates an owned OkHttp channel. It requires TLS 1.3, normal certificate/hostname verification, and current per-call bearer credentials. Unary deadlines are ten seconds; transport retries are disabled because mutation outcomes can be ambiguous. Inbound messages are limited to 1 MiB and decoded metadata to 16 KiB. Close the client to cancel its streams and release the channel. Do not await channel termination on the main thread.

`MemoryAccessTokens` stores only the current session token, supports replacement/clearing, and redacts its string representation. It does not perform sign-in, refresh, expiry validation, or persistence. The server verifies the opaque JWT. Replacing a token affects new calls; explicitly cancel/reconnect existing streams when identity changes. Do not pass tokens in endpoints, logs, build arguments, or saved state.

## JVM validation

Use the JDK/Gradle setup in the [Android README](../README.md):

```sh
android/gradlew -p android :network:test
```

The Go wire test is explicitly skipped unless `JAMKIT_GO_FIXTURE` points to the fixture executable. To include it, from the repository root:

```sh
(cd backend && go build -o ../.tooling/jamkit-android-fixture ./internal/transport/testdata/androidfixture)
JAMKIT_GO_FIXTURE="$PWD/.tooling/jamkit-android-fixture" \
  android/gradlew -p android :network:test
```

Create `.tooling` first on a fresh checkout. The fixture binds IPv4 loopback, generates ephemeral TLS and JWT keys, publishes private temporary configuration, and stops after two minutes at the latest. The Kotlin test terminates it and deletes its temporary directory. It verifies JWT-authenticated room creation, an elapsed-mode snapshot/recovery boundary, a matched clock probe/reply, and rejection of an invalid token. No external server or database is used.

## Integration gates

The development room UI and native binding are wired. Production identity provisioning, encrypted durable credential storage, platform network-change integration and device validation remain unfinished. Before using this transport on Android, initialize a current TLS provider before the first channel as required by the [official gRPC Android guidance](https://github.com/grpc/grpc-java/blob/master/SECURITY.md). In particular, minimum-SDK devices cannot be assumed to support TLS 1.3 with their original provider. There is no plaintext fallback. JVM TLS success does not establish Android TLS support, device behavior, or audio alignment. See [ADR 0017](../../docs/adr/0017-kotlin-protocol-and-tls-transport.md).

## Room session ownership

Launch `RoomSession(client, roomId, participantId).run()` in a lifecycle-owned coroutine scope. A session is single-use and owns its stream; the caller still owns/closes the shared `JamRpcClient`. Collect `state` for the current connection and immutable room replica. Reconnecting state can retain an old room for display, but only `Ready` permits commands. `StateFlow` can skip intermediate values; it is not an ordered source for synchronization events.

`submit` accepts user mutation payloads, generates a request ID, and stamps the current version and epoch. It reports local admission separately from the later `CommandOutcome`. One command may be pending. `Accepted` requires a correlated server confirmation and local catchup; a confirmation received before disconnect remains known even if catchup needs recovery. Recovery from the same epoch cannot move behind an observed state or an accepted command. A result lost during disconnection becomes `Uncertain`, is never replayed, and blocks new mutations until the caller explicitly acknowledges that uncertainty after examining the recovered room. Older servers without opt-in confirmation support will time out pending commands rather than cause a fabricated success.

`sendSignal` accepts only clock/readiness/drift payloads, which must be regenerated after reconnect. `latestPrivateEvent` is latest diagnostic state, not a lossless reply stream. Close/cancel a session when leaving the room or switching identity. This model alone does not perform native playback; the app coordinator now constructs the separate playback binding. See [ADR 0018](../../docs/adr/0018-kotlin-room-session-and-command-confirmations.md).

## Managed clock sampling

By default, the session calibrates with five matched elapsed-clock probes after recovery and then samples periodically. It processes each reply in the receive path before StateFlow publication, retaining at most sixteen exchanges and preferring the faster half. Probes expire after two seconds; samples expire after ten seconds with an experimental 200 ppm uncertainty aging allowance. `clockSamples` counts fresh exchanges; `ClockEstimate.samples` counts the selected faster subset. Neither establishes output latency or audible alignment.

`resampleClock` clears estimates/pending probes and advances `clockRevision`, while preserving unique probe IDs. Use the same elapsed source for session, media observations and deadline dispatch. Android callers should use the new `AndroidJamPlayback` binding rather than mix JVM `System.nanoTime` with Android elapsed realtime. Readiness/drift signals remain caller operations; automatic clock sampling owns its own probes. `driftFeedback` preserves the latest assessment, receipt timestamp and the server-echoed playback version/observation instant so corrections can be fenced. Legacy assessments without those fields must not trigger a native seek.

## Development trust and identity

`getIdentity` discovers the verified JWT subject and expiry from the real server. `openWithCertificate` accepts one bounded, valid, explicitly selected X.509 certificate as a channel-local trust anchor. It preserves TLS 1.3 and hostname checks; it never installs a global CA or disables verification. The Android development connector initializes the platform TLS provider before opening a channel, with bundled Conscrypt fallback when required. JVM success does not establish device compatibility. See [ADR 0020](../../docs/adr/0020-android-room-ui-and-development-connection.md).

## Explicit retry after a transient outage

When its bounded automatic round is exhausted by transport, timeout or outgoing-pressure failures, `RoomSession.run()` remains alive in `WaitingForRetry` with no active RPC. Call `retryConnection()` for one explicit new bounded round, or close/cancel the session on leave. Repeated clicks are rejected after admission. `reconnects` remains cumulative and `retryRounds` counts explicit rounds. Clock resampling and route callbacks do not initiate retries.

The same snapshot/cursor, uncertain result and confirmed recovery floor remain in memory. A fresh stream recovers and calibrates before output; old commands are not replayed. An uncertain command still blocks new mutations until acknowledged after Ready. Authentication/permission/missing-room errors and exhausted protocol failures remain terminal, with no explicit wake. Closing interrupts parking and queued wake requests. See [ADR 0023](../../docs/adr/0023-explicit-recovery-after-retry-exhaustion.md).
