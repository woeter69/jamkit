# ADR 0002: Server timeline and provider independence

Status: Accepted for initial implementation.

Context: Devices have different clock epochs, network delay, and audio provider capabilities. A broadcast "play now" cannot offer controlled synchronization.

Decision: The server defines a versioned playback timeline and future scheduled start. Clients estimate server offset with four-timestamp exchanges and map deadlines to local monotonic clocks. Provider adapters declare capabilities. The first demonstration uses deterministic virtual playback.

Consequences: Clock uncertainty and preparation time affect lead time. Audible output may differ from provider-reported position. Apple Music synchronization remains gated by verified APIs and permitted usage.
