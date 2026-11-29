# ADR 0021: Native invitation links and QR codes

Status: Accepted; implementation and initial host checks complete. Native device validation remains open.

## Context

The product requires expiring invitation codes, links and QR images. The server already issues random expiring codes and rejects them after expiry or room end. Android previously shared only the code. No public Jamkit domain, production account provider or app-link association is configured. The app must continue to open on the local player when launched normally and must not move an active room or credentials to a server chosen by an incoming link.

## Decision

- Define `jamkit://join/<code>?host=<encoded-host>&port=<port>`. Use the existing validated endpoint and a bounded URL-safe admission code. Carry no JWT, identity, certificate, TLS override or automatic playback command. Strictly reject unrelated schemes/authorities, user info, paths, fragments, duplicate/unknown parameters, malformed encoding, controls, oversized input and invalid endpoint/port forms. Redact the code in object string representations.
- This is a custom URI, not a verified Android App Link or a web landing page. Production verified links require a controlled HTTPS domain and deployed association file. Do not invent a domain or weaken TLS to make the development path appear production-ready.
- Accept `ACTION_VIEW` through the existing activity's manifest filter on cold start and `onNewIntent`. Keep only the latest parsed invitation in owner-dispatcher memory. Invalid input becomes a generic dismissible state without echoing raw input. Clear the consumed activity URI and do not replay it on recreation. No network call or provider operation occurs merely because an invitation arrived.
- Navigate to Jam once per incoming event, preserving later user tab choices. An explicit Join action requires an authenticated Ready connection to the invitation's exact canonical server. Show the server before confirmation. A different connection requires explicit disconnection/reconnection with the user's own credentials. An active room must be left first. Failed joining retains the invitation; successful joining dismisses only that event, preserving a newer arrival.
- Share code, server and link through the native chooser. Show the server-supplied expiry and stop sharing when expired or the room is not Ready. Expiry is enforced by the server; local time controls presentation only. This stage does not add invite rotation, camera permission or an in-app QR scanner.
- Generate QR modules off the main thread with pinned ZXing core 3.5.4. Use medium error correction, four-module quiet zones, opaque black/white contrast, and integer-pixel module edges. Render with native Compose Canvas in a scrollable Material dialog. Keep the code/server as selectable text and provide a QR accessibility description. Dismiss the QR when connection or expiry invalidates sharing. No persistent media/cache or image-generation service is needed.

## Consequences and validation

Android can receive and share native room invitations without fabricating production identity or website ownership. Normal launcher behavior remains local-player-first. Release builds still cannot sign in. Custom scheme dispatch and external camera/QR-reader behavior require device checks; other applications can register the same scheme.

Parser and model checks cover bounded input, endpoint matching, explicit confirmation, failed joins, active-room preservation and newer-event fencing. The real two-participant Go integration now joins through a parsed invitation after explicit confirmation. Host UI/activity tests cover routing, navigation, roles, expiry and QR rendering; decoder round trips must verify the exact payload rather than only that a bitmap exists. Native finish review remains recapture pending real device/emulator evidence.

## Sources

Reviewed 2026-11-28: [Android deep-link creation and testing](https://developer.android.com/training/app-links/create-deeplinks), [verified App Links](https://developer.android.com/training/app-links/about), [ZXing 3.5.4](https://github.com/zxing/zxing/releases/tag/zxing-3.5.4) and [QRCodeWriter](https://github.com/zxing/zxing/blob/zxing-3.5.4/core/src/main/java/com/google/zxing/qrcode/QRCodeWriter.java). The current [Apple Developer Program agreement](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/) was rechecked; this stage uses original demo media and does not change the MusicKit gate.

The asynchronous QR render check uses an explicit queued `StandardTestDispatcher` for the legacy Compose test API's effect context. It preserves real background encoding and exact decoder assertions. A default/unconfined continuation publication failure and unsuccessful isolation attempts are retained in the [validation record](../validation/2026-11-28-invitations.md). Native validation remains separate.
