# Swift client foundation validation — 2026-11-29

## Implemented boundary

The new `apple/` Swift package contains public SwiftProtobuf messages and gRPC Swift 2 client declarations generated from all six shared schemas, plus a bounded room-event decoder and transactional ordered room replica. The replica validates snapshot/recovery boundaries, clock/session identities, unsigned sequence/version progression, playback bounds/status/generations and command stamping. It does not run a network session, own command uncertainty across reconnects, play audio or present UI. [ADR 0026](../adr/0026-swift-client-foundation.md) records dependencies, platform declarations and remaining work.

## Toolchain evidence

The workspace initially had no Swift executable. The official Swift 6.4.2 Ubuntu 24.04 x86_64 archive and detached signature were downloaded from `download.swift.org`. GnuPG verified the release signature using the published Swift 6.x signing fingerprint `52BB7E3DE28A71BE22EC05FFEF80A866B47A981F`; see the [raw verification](2026-11-29-swift-toolchain-signature.txt). The key was obtained from Swift's official HTTPS key bundle and matches the fingerprint on its installation page. A fresh local keyring has no Web of Trust certification, as the raw output notes.

This host is CachyOS/Arch with glibc 2.44, rather than Ubuntu. Local compatibility libraries were extracted under ignored `.tooling/`: Ubuntu `libncurses6`/`libtinfo6` 6.4+20240113-1ubuntu2.2, `libxml2` 2.9.14+dfsg-1.3ubuntu3.10 and `libicu74` 74.2-1ubuntu3.1. Their downloaded package SHA-256 values matched official Ubuntu HTTPS package metadata. No system package installation or loader configuration was changed.

The toolchain reports `Swift version 6.4.2 (swift-6.4.2-RELEASE)`, target `x86_64-unknown-linux-gnu`. Its default Swift Build service failed to propagate the local loader path to a linking subprocess. Final local commands explicitly used the native build backend, which retained that path. Swift 6.4 warns that this backend is deprecated. This is a documented host workaround, not evidence that the default build service or an Apple build works here.

Dependencies are pinned to SwiftProtobuf 1.41.0, gRPC Swift 2.4.4, gRPC Swift Protobuf 2.5.0 and resolved Swift Collections 1.7.6. `Package.resolved` records exact revisions. Buf 1.75.0 drives regeneration. The package declares iOS 18/macOS 15 to match gRPC Swift 2; these deployment declarations have not been compiled against Apple SDKs.

## Final commands and results

Local environment selected the ignored Swift toolchain in `PATH`, local compatibility libraries in `LD_LIBRARY_PATH`, workspace module/cache directories, `JAMKIT_SWIFT_BUILD_SYSTEM=native`, and the existing writable Go caches. From the repository root:

```sh
./scripts/generate-swift-proto.sh
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-tests-final-first.xml"
./scripts/test-swift.sh --xunit-output "$PWD/apple/.build/swift-tests-final-repeat.xml"
swift build --build-system native --package-path apple --configuration release --target JamkitCore --jobs 2
swift format lint --strict --configuration apple/.swift-format apple/Package.swift apple/Sources/JamkitCore/*.swift apple/Tests/JamkitCoreTests/*.swift
go -C backend test -race -count=1 ./internal/transport/testdata/swiftfixture
go -C backend vet ./internal/transport/testdata/swiftfixture
sh -n scripts/generate-swift-proto.sh scripts/test-swift.sh
git diff --check
```

The actual release invocation also supplied workspace Swift cache/configuration/security paths, as the scripts do. Twelve generated Swift files reproduced byte for byte after regeneration. Both final XCTest runs passed **17 cases, zero failures/errors/skips**: thirteen replica/decoder tests, three Go binary interoperability tests and one generated-service descriptor test. The Go fixture is explicitly built by the test script, so its interoperability cases were exercised. The Linux release `JamkitCore` target and its generated protocol/runtime dependencies compiled. Formatting, shell syntax, fixture race tests/vet and whitespace checks passed. The new workflow YAML was parsed locally; that is not a GitHub execution.

The initial nonparallel XCTest run passed, but Swift 6.4 produced only an empty Swift Testing XML file for that report option. The final script selects parallel XCTest with two workers and disables the unused Swift Testing runner. Both retained XML reports contain all seventeen actual cases, including the Go cases; no empty report is used as success evidence.

## Coverage

- Snapshot envelope and playback epoch mismatch; rejected updates leave replica state unchanged.
- Commands blocked before explicit recovery completion and after room end; duplicate boundaries/snapshots rejected.
- Private confirmations isolated from the shared cursor; shared gaps, regressing versions and changed epochs rejected.
- Unsigned progression through the signed-64 boundary and behavior at the maximum cursor without overflow.
- Presence, host transfer, permissions, queue, preparation, schedule, playback and room-end state updates.
- Invalid elapsed/position/duration/status/automatic-advance data; schedule generation mismatch; stale playback generations.
- Message-size rejection before protobuf decoding and malformed wire data.
- Go -> Swift -> Go -> Swift binary round trips covering nested queue/playback, clock probes, identity and library records, `UInt64.max`, `Int64.max`, Unicode and unknown-field retention. A Swift-created queue command is also decoded/reencoded by Go. These fixture values test wire range, not durable business limits.

The Go fixture is a bounded stdio helper, not a real server. It has its own race-tested round-trip and invalid-input checks. Swift generated declarations compile and their service/method/streaming descriptors are checked; no Swift RPC crosses TLS in this stage.

## Artifacts and remaining gates

Raw evidence: [generation](2026-11-29-swift-generation.txt), [first tests](2026-11-29-swift-tests-first.txt), [repeat tests](2026-11-29-swift-tests-repeat.txt), [first XML](2026-11-29-swift-tests-first.xml), [repeat XML](2026-11-29-swift-tests-repeat.xml), [Linux release build](2026-11-29-swift-release-build.txt), [format lint](2026-11-29-swift-format.txt), [Go fixture checks](2026-11-29-swift-fixture-go.txt), [whitespace output](2026-11-29-swift-diff-check.txt), [generation comparison](2026-11-29-swift-generated.json), [source hashes](2026-11-29-swift-sources.json) and [local artifact hashes](2026-11-29-swift-artifacts.json). Successful lint/whitespace outputs are empty. Artifacts are Linux Swift modules and the local Go helper, not Apple app binaries.

Production Go sources, shared schemas and Android code were unchanged. The latest full Go/PostgreSQL/race run remains the [admission-stage record](2026-11-29-admission.md). GitHub `main` was rechecked at the start and remains `04af2f02595cdef076e284f04026164a442701fd`; the new Swift workflow is local and has not run remotely.

SwiftUI/app packaging, AVAudioEngine, Keychain, TLS transport and per-call credentials, clock sampling, session retries/uncertainty, platform lifecycle/audio behavior, macOS/Xcode builds and device measurements remain open. The user has no Android device or accelerated runner available; none was requested or claimed here. Current [MusicKit documentation](https://developer.apple.com/documentation/musickit) and the [Apple agreement](https://developer.apple.com/support/downloads/terms/apple-developer-program/Apple-Developer-Program-License-Agreement-English.pdf) were rechecked; no SDK behavior, distributed-playback permission or MusicKit implementation is established by these checks.
