# ADR 0008: Separate-process headless client

Status: Accepted for local control-plane demonstrations.

Context: The original network simulator used three gRPC clients and a server inside one process. That proved the protocol path but could hide process startup, TLS trust, token distribution, and independent client clock handling.

Decision: Provide a Go participant CLI that connects to the standalone TLS server with a token read from a private file. Each process creates or joins a room, gathers five NTP-style clock samples, acknowledges preparation, maps the server schedule to a local Go timer, and may report synthetic drift. The host waits for a configured connected participant count, adds a demo queue item, then requests playback. A subprocess integration test starts the server and three clients with distinct signed identities. The local credential utility can write a token to a new mode-0600 file without printing it.

Consequences: The test verifies independent process boundaries and a common scheduled server timestamp. Timers stand in for audio output; their dispatch is subject to operating-system scheduling. The CLI does not implement reconnect policy, audio playback, or scale generation. Those remain separate work and cannot be inferred from this demonstration.
