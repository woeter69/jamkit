# ADR 0004: Room-owned queue and permission checks

Status: Accepted for the initial room engine.

Context: Queue ordering, votes, and playback permissions must agree with the room's state version. Letting transport handlers or clients edit queue state would allow conflicting order and forged permissions.

Decision: The room goroutine owns a bounded queue and the voter sets. Every queue mutation enters the same bounded command channel as playback. Add and vote are available to connected participants; removal is available to the host or the participant who added the item. Reorder is available to the host, or to any participant in collaborative playback mode. Host-controlled mode restricts playback starts to the connected host. Mutations require the current state version and a request ID. The actor sends copied queue snapshots to sessions.

Consequences: One room has a total order for queue and playback changes, and a slow client cannot block the actor. Voter sets are bounded by queue and participant limits. This is an initial permission policy; host transfer, removal, room end, richer voting rules, and reconnect semantics need separate implementation and tests.
