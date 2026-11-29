# ADR 0011: Explicit database migration and readiness checks

Status: Accepted and implemented for the Go foundation.

Context: SQL files and generated queries existed, but the standalone server did not connect to PostgreSQL or verify its schema. Repeated and concurrent migration commands need to avoid partial schema changes and detect edits to already applied SQL.

Decision: `cmd/migrate` reads `DATABASE_URL` and applies the embedded initial SQL transactionally. A transaction-scoped PostgreSQL advisory lock serializes commands. A schema version and SHA-256 checksum commit with the SQL; altered SQL and unsupported database versions are rejected. Future schema changes require a new migration and runner version.

When `DATABASE_URL` is configured, the standalone server connects and checks the schema before opening listeners. Schema changes remain an explicit operator action. Without a URL, the existing headless demo remains available. The loopback `/healthz` route reports process liveness. `/readyz` reports database connectivity, or explicitly identifies demo mode if no database is configured.

Consequences: CI applies migrations before backend tests. Integration tests use disposable schemas to verify idempotence, concurrent commands, checksum/version rejection, failed-migration rollback, committed preferences, transaction rollback, and the initial up/down SQL round trip. A TLS server test verifies readiness changes to 503 when its database pool is closed. This stage does not yet expose durable account, preferences, or saved-room RPCs; active room state stays in memory. The initial down SQL is exercised only in disposable test schemas; the migration command has no destructive rollback option.
