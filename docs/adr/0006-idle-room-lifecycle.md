# ADR 0006: Idle room lifecycle and bounded demo registry

Status: Accepted for the initial room engine.

Context: A room actor and its registry entry consume memory after all participants leave. A public create endpoint must also cap how many rooms it allocates.

Decision: Each room tracks its last successful activity. It expires after ten minutes without connected participants, including rooms never joined. Connected rooms do not expire on inactivity alone. The demo registry caps rooms at 128 and removes the room, invitation, and access map entry after the actor exits. The timer and registry monitor stop when the server context is canceled.

Consequences: Vacant rooms and their access metadata are reclaimed. This does not persist an active session across a process restart; saved room metadata remains a separate future storage concern. A production registry needs configurable limits, telemetry, and a reviewed retention policy.
