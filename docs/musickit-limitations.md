# Apple Music integration gate

Apple Music integration is a proposed later phase. No SDK signature, scheduling precision, authorization behavior, Android parity, or usage permission has been verified in this repository. Before implementation, review current official Apple developer documentation and terms, verify exact Swift and Android SDK availability, build a small capability probe on supported devices, and record results and dates.

Each user must authorize their own provider and meet subscription or entitlement requirements. Each device streams its own licensed audio. The server may sign developer tokens where required but never exposes private keys. The service must not download, proxy, redistribute, alter, or bypass protection on Apple Music audio. Do not rely on undocumented playback-rate changes or sample-accurate scheduled start. Explicit user initiation and autoplay restrictions must be investigated per platform.

The app must work in demo audio mode without Apple credentials. Collaborative queue and independent local playback can proceed where permitted. Distributed Apple Music synchronization remains disabled by default until both technical capability and permitted usage are established. Technical feasibility and platform permission are separate decisions.
