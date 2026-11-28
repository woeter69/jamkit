# ADR 0005: Timed playback transition and advisory drift

Status: Accepted for the headless synchronization engine.

Context: A scheduled start needs an authoritative state transition when its deadline arrives. Provider-reported position can diverge from the server timeline, but the server cannot assume it can alter every provider's playback.

Decision: The room actor schedules a timer when readiness completes, moves from `Scheduled` to `Playing` at the deadline, increments the state version, and broadcasts a playback state event. Drift reports are checked against the active playback version and the server's current timeline. A per-participant policy uses experimental 50 ms, 150 ms, and 500 ms bands, requires three persistent medium drift reports, considers high drift immediately, and applies a five-second suggestion cooldown. It suppresses seek suggestions when the client reports high clock uncertainty or lacks seek capability. A suggestion is sent only to the reporting participant; the server never manipulates audio or playback rate.

Consequences: The headless demo can measure timeline agreement and exercise drift decisions without Apple credentials. Suggestions are not evidence of audible correction. Client provider adapters must decide whether and how to act on a suggestion. Thresholds require measured tuning with controlled test audio.
