# ADR 0003: First headless demonstration boundary

Status: Accepted for the first implementation stage.

Context: The initial repository had no executable code. A clock estimator, room scheduler, and virtual clients can be validated before credentials, devices, or a network deployment are available.

Decision: Implement the first three-participant scenario in-process against the same room actor intended for the server. Each virtual participant has an independent wall-clock offset and receives a scheduled start through its own bounded event channel. Keep that simulation deterministic. An integration test uses generated gRPC streams over an in-memory listener to validate queue mutation, prepare, readiness, fan-out, and reconnect snapshot. A separate runnable demo uses ephemeral TLS on a loopback TCP socket and five clock probes per participant to schedule Go timers. These demonstrate control-plane behavior only; they do not measure external network or audible audio synchronization. The next stage must connect separate processes with production authentication.

Consequences: Tests run on Linux without Apple Music or PostgreSQL. Reported virtual skew is a mathematical scenario result, not a latency benchmark or playback accuracy claim.
