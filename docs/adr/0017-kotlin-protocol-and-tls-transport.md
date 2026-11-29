# ADR 0017: Kotlin protocol generation and TLS transport

Status: Accepted; transport stage. Native room state/recovery, synchronization, account sign-in and UI wiring remain unfinished.

## Context

The Android demo has a provider and local UI, while its shared protocol previously had only generated Go clients. A physical Android device is unavailable. Transport and wire interoperability can be checked independently on the JVM, without claiming native runtime or audio behavior.

## Decision

- Add `android/protocol` and `android/network` as JVM libraries consumed by the app. Generate Java lite messages, Java lite service descriptors, and Kotlin coroutine gRPC stubs directly from the authoritative root `protocol/` sources. Do not duplicate schemas or hand-maintain wire models. Generated files stay in ignored build directories. Existing protobuf package names and nested message names are preserved; no wire fields change.
- Pin protobuf Gradle plugin 0.10.1, protoc/protobuf-javalite 4.36.2, gRPC Java 1.86.0, and gRPC Kotlin 1.5.0. Use the existing JDK 21 and JVM 17 targets. These exact artifacts were selected after inspecting official generation examples and published Maven metadata.
- `JamRpcClient.open` constructs an OkHttp TLS channel using platform trust and normal hostname verification. Require TLS 1.3 and its standard AEAD cipher suites, matching the Go server minimum. An actual Go wire test exposed the default-client protocol mismatch; it was corrected in the shared builder used by production and tests. Inputs are a validated DNS/IPv4/unscoped IPv6 host and explicit port. No resolver URLs, plaintext option, trust-all mode, authority override, or production custom CA override is exposed. Android TLS-provider initialization remains an integration gate before exposing connection UI, following the official Android guidance.
- Bind bearer metadata using `CallCredentials`, reading the current token for each new call. Refuse to read or transmit credentials unless the transport reports privacy and integrity. Keep credentials only in an explicit memory holder; clear them on sign-out. Never include token content or source exceptions in error messages. No token is provisioned, refreshed, or persisted by this layer. Existing streams still require explicit cancellation/reconnection when credentials change.
- Unary calls have ten-second deadlines. Disable transport retries; callers must reconcile ambiguous mutations. Streaming uses coroutine Flow cancellation with normal transport flow control. Bound inbound messages to 1 MiB and decoded metadata to 16 KiB. The client owns and closes its channel without waiting on the UI thread. Reconnect, heartbeat, recovery fencing, clock probes, and pending-command decisions belong to the room session layer and are not silently simulated here.
- Verify credentials directly and test real loopback TLS using a Kotlin test service, including untrusted certificates, wrong hostnames, TLS 1.2-only peers, token replacement/clearing, deadlines, stream cancellation, and absence of automatic mutation retries. A separate opt-in test launches a freshly compiled ephemeral Go authenticated room service to verify actual Kotlin/Go messages and JWT interoperability. The Go fixture binds loopback, expires after two minutes, publishes private ephemeral test configuration, and is terminated by the test. It is not a development sign-in service.

## Consequences

The native app can compile shared Kotlin contracts and a transport independently of an emulator. The Listen-first flow remains; the Jam UI still explains the connection stage. No network permission or pretend connection state is added until integration. Passing JVM tests does not prove Android TLS behavior, lifecycle correctness, room recovery, synchronization, or audible output. Generated Kotlin library RPCs are not evidence that durable RPCs have been exercised from Android.

## Sources

Reviewed 2026-11-28: [official gRPC Kotlin generation example](https://github.com/grpc/grpc-kotlin/blob/master/examples/stub/build.gradle.kts), [protobuf Gradle plugin](https://github.com/google/protobuf-gradle-plugin), [gRPC Java TLS and call credentials](https://github.com/grpc/grpc-java/blob/master/SECURITY.md). The [MusicKit gate](../musickit-limitations.md) remains in effect; this stage adds no Apple API.

## Subsequent integration

[ADR 0020](0020-android-room-ui-and-development-connection.md) adds the debug development connection, selected-certificate trust, verified identity, provider initialization and room UI/lifecycle ownership. The integration boundaries described above record this earlier stage. Production sign-in and native device/audio validation remain open.
