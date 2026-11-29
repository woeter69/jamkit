# Kotlin transport validation — 2026-11-28

Latest artifact update: [native sync-core validation](2026-11-28-native-sync.md) contains current APK checksums and tests. Earlier artifacts below identify their own stage.

Earlier artifact update: [room-session validation](2026-11-28-kotlin-session.md) contains current APK checksums and the expanded test suite. Earlier hashes below identify their own stage.

## Scope

Generated lite protocol messages/descriptors and Kotlin gRPC clients, plus the JVM transport consumed by the Android app. See [ADR 0017](../adr/0017-kotlin-protocol-and-tls-transport.md). This is transport evidence, not native UI or audio approval.

GitHub `main` was checked again and remains `04af2f02595cdef076e284f04026164a442701fd`, matching local HEAD. Existing uncommitted implementation was preserved.

## Commands

Build the actual Go room-service test fixture from `backend/`:

```sh
GOCACHE=/tmp/jamkit-go-cache GOMODCACHE=/tmp/jamkit-go-mod \
  go build -o ../.tooling/jamkit-android-fixture ./internal/transport/testdata/androidfixture
GOCACHE=/tmp/jamkit-go-cache GOMODCACHE=/tmp/jamkit-go-mod \
  go vet ./internal/transport/testdata/androidfixture
```

Go build and vet passed. No production backend code or wire fields changed in this stage.

Use the JDK/SDK/cache environment in the [Android record](2026-11-28-android.md), plus:

```sh
export JAMKIT_GO_FIXTURE="$PWD/.tooling/jamkit-android-fixture"
android/gradlew -p android :network:test :app:assembleDebug :app:assembleDebugAndroidTest \
  :app:testDebugUnitTest :app:lintDebug :app:assembleRelease --no-daemon --console=plain
```

**BUILD SUCCESSFUL**: 141 tasks, 23 executed and 118 up to date. The debug APK, connected-test APK, and unsigned minified release APK were built. [Build log](2026-11-28-kotlin-build.txt); [current APK sizes/checksums](2026-11-28-kotlin-artifacts.json). The five existing audio/catalog JVM tests passed; the transport tests are listed separately below. App lint remains 0 errors and 12 warnings; [current lint summary](2026-11-28-kotlin-lint.json). Test-only Netty `SelfSignedCertificate` also emits compiler deprecation warnings.

## Transport assertions

- Four credential tests: session replacement/clearing/redaction; token bounds and header-character validation; refusal to read/transmit a token without encrypted transport; current credentials read for each new call, with generic failures that omit source exception text.
- Nine loopback TLS transport tests: endpoint validation (including IPv6); typed unary calls with refreshed credentials and ten-second deadlines; untrusted certificate refusal; TLS 1.2-only peer refusal; wrong-hostname refusal; typed duplex events and coroutine cancellation; oversized inbound message refusal; channel close canceling a live stream; and an unavailable mutation being invoked once without automatic retry.
- One actual Go interoperability test: create a room using an ephemeral EdDSA JWT, connect with elapsed-clock mode, receive the real room snapshot and recovery boundary, send a probe and match its identity/elapsed echo in the reply, then reject an invalid token. The test starts the authenticated Go room service using ephemeral keys and a private temporary directory, binds IPv4 loopback, and terminates/cleans it afterward. It does not contact an external service or database.

All 14 transport tests passed with **zero skipped tests**, including the actual Go check. [Credential results](2026-11-28-kotlin-credentials.xml), [TLS transport results](2026-11-28-kotlin-rpc.xml), [Go wire results](2026-11-28-kotlin-go.xml). Without `JAMKIT_GO_FIXTURE`, the Go check is explicitly skipped. The Gradle test inputs include both its configured path and executable contents so recompiling the same fixture path invalidates cached results.

The final repeat [test log](2026-11-28-kotlin-tests.txt) passed after tracking the fixture executable as an input. Forced regeneration produced **10 identical generated files**; [SHA-256 comparison](2026-11-28-kotlin-generation.json).

## Corrections driven by validation

The first actual-Go attempt used `localhost` against an IPv4-only fixture listener and received connection refusal. The fixture client now uses the explicit IPv4 address covered by its certificate. The next attempt failed the TLS handshake because the default client protocol did not match the server's TLS 1.3 minimum. The production/test shared channel builder now requires TLS 1.3 and its standard AEAD cipher suites. Positive Go interoperability and a TLS 1.2-only negative test cover this correction. A newly added JUnit method also initially inferred a Boolean return and was corrected to Unit before the final successful suite.

## Open gates

The app still starts in the local demo player. Jam UI wiring, Android TLS-provider initialization, sign-in/token provisioning, persistent credential storage, room-session recovery and command reconciliation, native clock synchronization, and background behavior remain unfinished. JVM tests do not verify Android platform trust/provider behavior. The existing emulator startup/instrumentation failures and missing physical audio validation remain open in the [Android record](2026-11-28-android.md). Generated library RPCs compile, but durable library calls have not been exercised from this client. The updated GitHub workflow has not been run on GitHub.
