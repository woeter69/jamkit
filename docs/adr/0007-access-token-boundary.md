# ADR 0007: Verified identity for the standalone server

Status: Accepted for the first standalone server.

Context: The loopback demonstration uses a shared bearer token and a client-supplied user header. Any participant with that shared token can impersonate another. A separately runnable server needs a verified identity before room access.

Decision: The standalone gRPC server accepts only Ed25519 signed JWT access tokens. It checks the signing method, signature, issuer, audience, issued-at time, expiration, token ID, and a maximum 15-minute lifetime. The verified subject becomes the room participant identity; the client user header has no authority. TLS 1.3 is required. The server reads only a public verification key. A local development command can create a key pair, a self-signed TLS certificate, and a five-minute token; it refuses to overwrite existing key files. A real account login and token issuance flow is separate work.

Consequences: A signed token can bind room actions to one subject without placing a signing key in the server process. Key distribution, revocation, account lookup, refresh, device storage, and production identity provider integration remain open. The local credential utility must never be used as a public login service.
