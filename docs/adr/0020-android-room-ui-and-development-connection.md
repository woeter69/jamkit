# ADR 0020: Android room UI and development connection

Status: Accepted; development path implemented. Production sign-in and native runtime validation remain open.

## Context

The Android app opens with the local demo player, as requested. Its room session, clock estimator and playback controller exist, but the previous screen could not connect them. The Go server verifies application JWTs and has no external sign-in or refresh service. The user has no device or accelerated runner available; the software emulator previously produced startup ANRs in both Jamkit and system apps.

## Decision

- Keep the local player as the first screen. Add a debug-only development connection accepting an existing application JWT, endpoint and optional public certificate. Release builds continue to explain unconfigured sign-in. Do not treat this as production authentication or add speculative external identity dependencies.
- Add `GetIdentity`, protected by the existing JWT verifier, returning the verified subject and token expiry. Do not trust caller-provided user IDs. Verify identity before create/join and compare the join result with it. This RPC does not mint tokens, refresh them, or create a sign-in session.
- Preserve the requested room name in the actor snapshot and additive protobuf state field. Older servers lacking identity discovery fail explicitly rather than guessing identity.
- Use session-memory token storage; never place tokens in UI state or saved-instance state. Mask and clear the input after submission. Close candidate channels on cancellation/failure and clear credentials at disconnection. Expired room authentication requires reconnection.
- Permit one bounded, currently valid X.509 public certificate selected through the document picker. Trust it only for that channel, display its SHA-256 fingerprint, retain hostname validation and TLS 1.3, and never use a trust-all manager. Prefer the platform TLS provider; install bundled Conscrypt only when the platform lacks TLS 1.3. Native fallback behavior still requires supported-device checks.
- Generate development TLS keys/certificates with ECDSA P-256 while retaining Ed25519 JWT signing. An ordered host test reproduced a Conscrypt TLS handshake failure with the prior Ed25519 server certificate and succeeded with P-256. Force the integration test to exercise the bundled provider's desktop counterpart regardless of UI-test order. This checks software compatibility, not native JNI/device behavior.
- Make the coordinator own connection and room transitions on the owner dispatcher. Cancel and join local preparation before room ownership. Cancel and join room binding cleanup before returning the shared provider to the local player. Repeated leave/cancel requests must not bypass outstanding cleanup. Foreground changes route to the actual binding; background output pauses immediately.
- Drive the Compose room surface from real verified identity, snapshots, command outcomes and playback states. Apply client role/pending/uncertainty gates while retaining server authorization. Wire create/join, queue, play/pause/seek, host administration, explicit uncertain-command review and local playback recovery. Do not automatically repeat an uncertain create call.
- Keep native Material 3 controls, semantic colors, large-text scrolling and expanded navigation. Show timing only from the session estimator, behind an explicit details action. Apple Music remains disabled.

## Consequences and evidence

This enables a development multiplayer control path with original local demo media. It does not complete production sign-in, secure persistent credential storage, native TLS/provider compatibility, physical audio synchronization or background media service support.

Coordinator tests check ownership/cancellation and failure paths. Compose host tests check actions, roles, token restoration, large text and expanded navigation. A real Go/TLS test runs two coordinator participants through verified identity, create/join, clock calibration, queue selection, software playback, pause, host transfer and end. Its fake audio providers make no sound. Robolectric renders are host fixture images; the native finish review remains open pending device captures. See the [validation record](../validation/2026-11-28-room-ui.md).

Platform references: [Android security providers](https://developer.android.com/privacy-and-security/security-gms-provider), [Conscrypt 2.10 capabilities](https://github.com/google/conscrypt/blob/2.10.0/CAPABILITIES.md), [Robolectric native graphics](https://robolectric.org/graphics/), and the repository's [MusicKit gate](../musickit-limitations.md).
