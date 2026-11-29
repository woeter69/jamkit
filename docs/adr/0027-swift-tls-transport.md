# ADR 0027: Scoped Swift TLS transport and per-call credentials

Status: Accepted; Linux transport implementation. Apple networking/device validation remains open.

## Context

Generated Swift declarations and recovery validation do not establish a working network connection. The next layer needs authenticated unary and bidirectional calls, explicit channel ownership, bounded payloads and cancellation. Mutation retries remain a session-level decision because a failed response can hide an applied command.

## Decision

- Add `JamkitNetwork`, pinning gRPC Swift NIO Transport 2.13.3, SwiftNIO 2.105.2 and NIOSSL 2.37.8 alongside the existing generated runtime dependencies. Keep all resolved revisions in `Package.resolved`.
- Start with the documented POSIX transport on Linux. Its API supports Darwin, but upstream strongly recommends Transport Services for Apple apps. Selecting and validating that native adapter remains an Apple-platform implementation gate; Linux checks do not approve a deployed Apple transport.
- Accept a bounded ASCII DNS host or unbracketed IP plus an explicit valid port. Normalize DNS case, reject resolver URLs, authority overrides, paths, credentials, zones and malformed literals. Internationalized DNS names must be supplied in ASCII form.
- Support system roots or one explicitly selected public X509 certificate. Preserve full DNS/peer-IP verification in both cases. The selection does not provision identity or become a global trust change.
- Require TLS 1.3 and HTTP/2 ALPN. The transport's standard TLS adapter hardcodes a TLS 1.2 minimum, so use its documented `customSecure` plus `onCreateTCPConnection` hook to insert a fully verifying NIOSSL handler at the start of the pipeline with a TLS 1.3-only context. No custom certificate-verification callback or authority override is provided.
- Scope channel ownership to `withJamRPCClient`. Run connections as a structured child task; cancel and join it on closure exit or caller cancellation. Do not leave detached connection runners. A retained client reference cannot restart the stopped channel.
- Fetch the current token for each new call, including a new stream, through a Sendable source. Supply an actor-backed memory source with replacement, clearing, bounded ASCII token validation and redacted descriptions. The source must return promptly; authentication/refresh and secure persistence belong outside credential lookup. Source failures become a generic unauthenticated error without retaining their cause.
- Bind both JamService and LibraryService wrappers to the same scoped channel and token source. Cap request/response messages at 64 KiB. Unary RPC deadlines default to ten seconds and may be shortened; stream lifetime is owned by its caller. Configure no retry/hedging execution policy and no wait-for-ready queue. Stream producers and consumers use the runtime's backpressure directly, without an additional application queue.

Call options alone did not reject an oversized outgoing request in the pinned runtime. Add bounded protobuf serializers/deserializers and preflight unary serialization before dispatch, so a local size error is not hidden by a later transport failure. The pinned transport rejects an oversized inbound frame before decoding but reports `Internal`; retain that observed status rather than reclassifying arbitrary stream errors. The preflight repeats encoding for unary calls; performance work requires measurements.

## Consequences

This layer supplies transport, not room-session recovery. Reconnect budgets, heartbeat/watchdog, clock sampling, confirmation floors and uncertain commands still need a Swift session owner before native room controls can use it. Tokens are not issued, persisted or refreshed. Replacing a token affects subsequent calls; an existing stream retains its original identity and the server's expiry policy.

Tests use the existing ephemeral Go fixture with bounded opt-in fault controls. It now issues a server leaf from a separate ephemeral CA instead of trusting a self-signed server leaf. The old profile failed NIOSSL verification; the proper CA/leaf chain passes without relaxing verification. The default identities, loopback endpoint and TLS 1.3 room behavior remain compatible with Android tests. The fixture can serve a wrong hostname, TLS 1.2, a delayed identity RPC or oversized response only when explicitly requested by tests. No production server accepts those controls.

Apply the same CA/leaf profile to `cmd/devcredentials` so the documented standalone flow works with Swift too. Emit the public `tls-ca.pem` path as `tls_ca_cert`; keep `tls-server.pem`/`tls-server.key` for server configuration. Discard the development CA private key after signing. Require a new private output directory, reject existing directories before writing, and remove partial credentials on a creation error. Update client `-ca` examples to use the CA. Earlier development credentials require regeneration in a fresh directory and corresponding token/server/client updates. A Swift test builds and runs the actual utility and standalone server, verifying identity and full room recovery through its real clock/admission interceptors.

Apple SDK builds, native trust behavior, Transport Services integration, Keychain, lifecycle/audio and device measurements remain unverified. MusicKit stays behind its existing policy/capability gate.

## Sources

Inspected 2026-11-29: pinned transport `Config+TLS.swift`, `NIOSSL+GRPC.swift`, `HTTP2ClientTransport+Posix.swift`; NIOSSL certificate/hostname verification and configuration sources; gRPC Swift `GRPCClient`, `CallOptions` and one-shot executor sources. Public references: [transport repository](https://github.com/grpc/grpc-swift-nio-transport), [NIOSSL](https://github.com/apple/swift-nio-ssl), [gRPC Swift lifecycle](https://swiftpackageindex.com/grpc/grpc-swift-2/2.4.4/documentation/grpccore/grpcclient), [Go X509 creation/verification](https://pkg.go.dev/crypto/x509).

The [validation record](../validation/2026-11-29-swift-transport.md) separates Linux evidence from Apple platform gates.
