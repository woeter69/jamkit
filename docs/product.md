# Product definition

## Users and core experience

A host creates a private Jam, chooses host-controlled or collaborative playback, and shares an expiring invite code, deep link, or QR code. Guests join on their own devices, see participants and a shared queue, add and vote on songs, and receive synchronized playback commands. The host may remove participants, transfer host, or end the room. Guests may leave and reconnect. Every visible control must work or explain its unavailable state.

## Functional scope

- Rooms: create, join, leave, end, expire, reconnect, migrate host, list presence and readiness.
- Queue: add, remove, reorder, vote, resolve provider-specific availability, and advance tracks.
- Playback: prepare, schedule, play, pause, seek, report status, and recover after interruption.
- Invitations: random codes with expiration, deep links, QR images, revocation on room end.
- Permissions: server-enforced host-controlled and collaborative modes; explicit rules for each command.
- Diagnostics: RTT, offset, uncertainty, jitter, expected and observed position, drift, readiness, dropped events, and corrections.
- Demo mode: independent local audio and deterministic virtual playback; no Apple credentials.
- Apple Music mode: each participant authorizes and streams locally; enable only after documented capability and policy review.

## User flows

1. Host signs in, creates room, selects mode, receives invite and room state.
2. Guest opens invite, authenticates, joins, connects stream, receives full snapshot, and starts clock sampling.
3. Host selects a track. Server sends preparation request. Ready guests acknowledge. Server chooses a future timestamp and broadcasts a versioned schedule.
4. Clients map that timestamp to local monotonic deadlines, start provider playback where permitted, then report position and status.
5. A disconnected client reconnects with session identity and last sequence, receives missed events or a fresh snapshot, resamples its clock, and rejoins the current timeline.

## Success criterion for first demonstration

A headless server plus at least three simulated participants create/join a room, add a track, acknowledge preparation, receive one scheduled start, run independent clocks, and report expected versus actual position through a disconnect/reconnect. Results are measured and labeled simulated.

## Out of scope for the first demonstration

Real Apple Music playback, native app release, production scale claims, cross-instance room ownership, audible synchronization claims, and unattended Apple Music autoplay.
