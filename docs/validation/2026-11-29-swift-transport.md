# Swift TLS transport validation — 2026-11-29

## Change and practical setup

`JamkitNetwork` adds a scoped POSIX gRPC client with TLS 1.3, full certificate verification, system or explicitly selected certificate trust, per-call memory credentials, bounded protobuf codecs and room/library RPC wrappers. The connection task is canceled and joined when its async scope ends. No retry/hedging execution policy is configured. [ADR 0027](../adr/0027-swift-tls-transport.md) records policy and platform boundaries.

The local credential utility now emits a proper development CA and signed server leaf. **Clients trust `tls-ca.pem`; the server still uses `tls-server.pem` and `tls-server.key`.** JSON output adds `tls_ca_cert`. Generate into a new output directory, update server paths/tokens/client trust together, and keep private keys on the host. The CA signing key is discarded after signing. Credential creation rejects existing directories before writing and removes partial new credentials on creation failure. Token-file writes remain exclusive. Existing credentials are never overwritten.

This change addresses actual standalone setup as well as the test fixture: Swift now launches the real `cmd/devcredentials` and `cmd/server`, authenticates over TLS and completes room snapshot recovery with the standalone clock/admission interceptors active. No external database is used by that Swift test.

## Toolchains and results

Linux Swift 6.4.2, Go `go1.27.4-X:nodwarf5 linux/amd64`, PostgreSQL 17.11, and the existing Android JDK/Gradle toolchain. Swift uses the same signed official toolchain, local compatibility libraries and explicit native build-backend workaround recorded in the [foundation record](2026-11-29-swift-foundation.md). Only the known native-backend deprecation warning remains in final Swift logs. No Apple SDK was available.

Pinned new dependencies: gRPC Swift NIO Transport 2.13.3, SwiftNIO 2.105.2 and NIOSSL 2.37.8; all transitive revisions are in `apple/Package.resolved`. SwiftProtobuf/gRPC generation remains pinned to the foundation versions. All twelve generated files remained byte-identical after regeneration.

Final checks:

| Check | Result |
| --- | --- |
| Swift XCTest, two complete runs | **33 passed each**, zero failures/errors/skips |
| Linux release `JamkitNetwork` target | Passed, including transport/runtime dependencies |
| Android JVM/host regression with rebuilt Go fixture | **143 passed**, zero failures/errors/skips |
| Full Go tests against disposable PostgreSQL | **126 cases including subtests, 16 packages**, zero failures/skips |
| Full Go race run against that PostgreSQL instance | Same 126 cases/16 packages passed |
| Explicit Go testdata helper race tests | Three cases across two helper packages passed |
| Go vet, handwritten Swift format lint, shell syntax, whitespace | Passed |

The Go full suite includes separate-process participant/load checks using the new CA file. Those helper processes are ordinary Go builds; they are not themselves race-instrumented. PostgreSQL was stopped after validation. Android application source was unchanged, and its test tasks were explicitly cleaned before rerunning; no Android packaging/device result is claimed for this stage.

Commands, with workspace Swift caches, the local loader path and `JAMKIT_SWIFT_BUILD_SYSTEM=native` selected:

```sh
./scripts/generate-swift-proto.sh
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-transport-first.xml"
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-transport-repeat.xml"
swift build --build-system native --package-path apple --configuration release --target JamkitNetwork --jobs 2
go -C backend test -json -count=1 ./...
go -C backend test -json -race -count=1 ./...
go -C backend test -race -count=1 ./internal/transport/testdata/androidfixture ./internal/transport/testdata/swiftfixture
go -C backend vet ./... ./internal/transport/testdata/androidfixture ./internal/transport/testdata/swiftfixture
android/gradlew -p android :network:cleanTest :app:cleanTestDebugUnitTest :network:test :app:testDebugUnitTest --no-daemon --console=plain
```

Swift scripts build and export paths for both Go fixtures, the standalone server and credential utility so all interoperability cases run. Android used `JAMKIT_GO_FIXTURE` pointing at the freshly rebuilt shared network fixture. Direct Swift test invocation without those fixture paths skips the corresponding cases; neither retained run has skips. Release build commands also supplied explicit workspace cache/configuration/security paths. Formatting and shell syntax commands covered all handwritten Swift and both scripts.

## Exercised behavior

- ASCII host/port validation, DNS case normalization, IP literals, and rejection of resolver URLs, user info, paths, malformed labels/literals, zones and invalid ports.
- Token format bounds, actor replacement/clearing and redacted descriptions. A throwing source becomes a generic unauthenticated error without its private diagnostic cause. A validly formatted but invalid JWT is rejected by Go. Replacing a token changes the verified identity of later calls on the same channel.
- Successful TLS 1.3 with selected CA through both DNS and IP verification. System roots reject the unknown fixture CA; selecting that CA still rejects a wrong hostname. A TLS 1.2-only server is rejected.
- Identity, create/join, live state fetch, full elapsed snapshot recovery and one queue mutation with an opt-in private command confirmation. Another identity cannot fetch the room before admission/stream attachment. Authenticated unconfigured library RPCs return the expected failure; durable Swift CRUD is compiled but not exercised against PostgreSQL here.
- Caller cancellation of an established stream, response-handler return canceling the request producer, and a retained client failing after scope exit. Cancellation completed inside the test's five-second observation bound; this is not a device/network latency guarantee.
- A delayed identity response exceeds a 100 ms RPC deadline. A 70,000-byte outgoing request is rejected before dispatch; a 70,000-byte response is rejected. Bounded serializer/deserializer unit tests also cover local size failures.
- Actual standalone server and credential utility: generated public CA, verified subject, real named room and completed recovery, followed by client/server cleanup. Utility tests validate CA/leaf roles and signature, localhost/loopback verification, wrong-host rejection, expected files/private-key permissions and untouched preexisting directories.

## Findings corrected during validation

The original fixture's self-signed server leaf failed NIOSSL certificate verification. A separate CA and signed leaf passed while full verification remained enabled. The development utility had the same profile, so it was corrected too and covered by the actual standalone test. Android regression checks verified the updated fixture chain.

The first cancellation test could wait forever for readiness if its child failed before recovery. After identifying that missing cleanup, the specific live test run was interrupted, its identified child processes were confirmed gone, and the helper was fixed to finish the readiness signal on every task exit. Final tests have no readiness hang.

Call options alone allowed the oversized outgoing request to reach Go. The wrapper now preflights unary serialization and uses bounded codecs for unary/streaming messages. The pinned transport rejects oversized inbound frames before deserialization but maps that failure to `Internal`; tests and documentation retain that observed behavior. Stream-producer serialization failures can surface as transport errors. Interrupted mutations therefore remain potentially uncertain; this layer does not replay them. Unary preflight repeats encoding, and no performance optimization or benchmark result is claimed.

## Evidence and remaining gates

Evidence: [first tests](2026-11-29-swift-transport-tests-first.txt), [repeat tests](2026-11-29-swift-transport-tests-repeat.txt), [first XML](2026-11-29-swift-transport-tests-first.xml), [repeat XML](2026-11-29-swift-transport-tests-repeat.xml), [release build](2026-11-29-swift-transport-release.txt), [generation](2026-11-29-swift-transport-generation.txt), [Go tests](2026-11-29-swift-transport-go-tests.jsonl), [Go race](2026-11-29-swift-transport-go-race.jsonl), [helper checks](2026-11-29-swift-transport-go-fixtures.txt), [vet](2026-11-29-swift-transport-vet.txt), [Android test log](2026-11-29-swift-transport-android-tests.txt), [Android case inventory](2026-11-29-swift-transport-android-checks.json), [format lint](2026-11-29-swift-transport-format.txt), [whitespace output](2026-11-29-swift-transport-diff-check.txt), [generation comparison](2026-11-29-swift-transport-generated.json), [source hashes](2026-11-29-swift-transport-sources.json) and [artifact hashes](2026-11-29-swift-transport-artifacts.json). Successful vet/lint/whitespace outputs are empty. Artifacts are local Linux modules and Go executables, not Apple apps.

GitHub `main` was rechecked at the start and remains `04af2f02595cdef076e284f04026164a442701fd`. Local CI configuration has not been published or run on GitHub. Official dependency APIs were inspected in pinned source; [Go X509 documentation](https://pkg.go.dev/crypto/x509) supports the certificate profile. No MusicKit behavior or policy permission changed.

Swift room-session retry/uncertainty/clock ownership, native Transport Services integration, Keychain/sign-in, SwiftUI, native demo audio, Apple SDK builds and actual device/audio measurements remain open. The POSIX transport is Linux-verified; upstream recommends Transport Services for deployed Apple apps. The user has no Android device/accelerated runner available, and no new device/emulator claim is made.
