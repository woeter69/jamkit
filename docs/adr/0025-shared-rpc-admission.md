# ADR 0025: Shared RPC admission by socket IP and verified account

Status: Accepted; initial standalone-server policy implemented. Deployment tuning remains open.

## Context

Room, stream and event caps did not limit repeated unary calls across room and library services. Separate tokens, connections and methods must not give one verified account independent admission budgets. Unauthenticated traffic needs protection before JWT verification, and the admission tables themselves must have a memory bound.

## Decision

Install shared unary and stream admission interceptors in the standalone TLS server, inside the existing clock fence. Both registered services use the same tables. The local shared-token demo and Android test fixture do not install this standalone policy.

| Key | Refill | Initial/maximum burst | Concurrent handlers | Registry cap |
| --- | ---: | ---: | ---: | ---: |
| Canonical socket IP | 60 RPC admissions/s | 120 | 64 | 4,096 IPs |
| Verified JWT subject | 20 RPC admissions/s | 40 | 8 | 4,096 subjects |

Use the gRPC TCP peer's actual IP, excluding its source port and normalizing IPv4-mapped IPv6 addresses. Ignore `Forwarded`, `X-Forwarded-For` and client identity headers. Missing or unsupported peer addresses fail with `Unavailable`; the standalone listener is TCP. A proxy therefore shares one socket-IP budget until an authenticated proxy-address design is implemented.

Acquire and charge the IP budget before verifying credentials. Invalid JWTs cannot allocate account entries and still consume admitted IP tokens. Use only the verified JWT subject for the account budget; token rotation, changing source IP or spoofing user headers does not reset it. Release the IP reservation when authentication or account admission fails. A rejected account attempt still consumes the admitted IP token. Rate/concurrency/registry exhaustion returns `ResourceExhausted` before dispatching a service handler.

Each admitted unary call holds both concurrency reservations until its handler ends. Each stream holds them for its entire handler lifetime. Release reservations on normal completion, error, cancellation and panic unwinding; release is idempotent. A stream consumes one admission token, while its messages retain the existing per-stream event budget. Rate tokens are not refunded after completed or failed handlers.

Keep at most 4,096 entries in each table. When a new key needs a full registry, prune only entries with no active reservations and at least ten minutes of inactivity. Never evict live or recent keys to admit a new one. Reject new keys if no space remains. Reservations update last use when released. Refill is capped at the initial burst, uses Go monotonic time in production, and does not refill on a backward injected clock.

## Consequences

These are initial fixed policy values, not measured production capacity. Shared NATs and proxies can hit the aggregate IP limits; eight long-lived streams can occupy all account slots, including space needed for unary calls. Registry pressure can reject a new legitimate key until idle entries expire. Process restart resets budgets. There is no distributed limiter, proxy trust, TLS connection/handshake quota, IP-prefix aggregation, per-method cost model or transport-level flood protection in this stage. Health endpoints keep their existing loopback boundary and are outside the RPC limiter.

The service still verifies credentials itself, including its existing stream token-expiry enforcement. Admission does not replace authorization, room caps, stream caps, library concurrency/deadlines or event budgets. No credential, subject or IP is added to logs or responses by the limiter.

## Evidence

Deterministic tests cover refill, burst caps, backward time, concurrent reservations, release, bounded registry/idle eviction, identity and IP normalization, invalid authentication and forwarding-header rejection. Real TLS tests cover shared account budgets across services, rotated tokens and connections; independent accounts; IP aggregation; rejected mutations; stream concurrency and cancellation cleanup. See the [validation record](../validation/2026-11-29-admission.md).

Official references reviewed 2026-11-29: [gRPC peer context](https://pkg.go.dev/google.golang.org/grpc/peer), [gRPC status codes](https://grpc.io/docs/guides/status-codes/).
