# Apple Music integration gate

Apple Music integration is a proposed later phase. On 2026-11-28, the official Apple Developer Program License Agreement and MusicKit documentation were reviewed. The agreement requires users to initiate playback and restricts synchronization of MusicKit content with other content unless Apple permits it in documentation. The documentation identifies `ApplicationMusicPlayer`, `MusicAuthorization`, and subscription capability checks. No SDK signature, scheduling precision, Android parity, device behavior, or permission for this project's cross-device synchronized playback has been verified. Before implementation, verify exact Swift and Android SDK availability, build a capability probe on supported devices, and record results and dates.

Sources: [Apple Developer Program License Agreement](https://developer.apple.com/support/terms/apple-developer-program-license-agreement/), [MusicKit documentation](https://developer.apple.com/documentation/musickit), [ApplicationMusicPlayer documentation](https://developer.apple.com/documentation/musickit/applicationmusicplayer).

Each user must authorize their own provider and meet subscription or entitlement requirements. Each device streams its own licensed audio. The server may sign developer tokens where required but never exposes private keys. The service must not download, proxy, redistribute, alter, or bypass protection on Apple Music audio. Do not rely on undocumented playback-rate changes or sample-accurate scheduled start. Explicit user initiation and autoplay restrictions must be investigated per platform.

The app must work in demo audio mode without Apple credentials. Collaborative queue and independent local playback can proceed where permitted. Distributed Apple Music synchronization remains disabled by default until both technical capability and permitted usage are established. Technical feasibility and platform permission are separate decisions.

The 2026-11-29 Swift foundation stage rechecked the current official agreement and MusicKit documentation. It adds shared contracts and recovery validation only. No MusicKit framework code, SDK signature probe, authorization/subscription flow, Apple platform build or distributed playback permission was established.

The 2026-11-29 Swift demo playback binding rechecked section 3.3.6(D) of the current official agreement and MusicKit documentation. It accepts independently resolved `demo` tracks only and adds no MusicKit calls or licensed audio. Apple SDK/device capability and distributed-playback permission remain unverified.
