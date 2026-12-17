# Authentication

Registration, login and profile endpoints reject query parameters with HTTP 400. Send credentials only in the JSON body.

POST /api/v1/auth/register accepts JSON email and password. Email is trimmed and lowercased. Use at least eight characters and at most 72 UTF-8 bytes for the password. Whitespace alone is invalid. The API stores a bcrypt hash and returns id, email and role user (201). Duplicate email returns 409.

POST /api/v1/auth/login takes the same fields and returns access_token and token_type (200). Invalid credentials return 401 INVALID_CREDENTIALS. Send `Authorization: Bearer <access_token>` to GET /api/v1/users/me. Use HTTPS outside local development.

Use the same JWT_ISSUER and random JWT_SECRET with at least 256 bits of entropy across replicas. HS256 tokens carry the role until expiry. ACCESS_TOKEN_TTL defaults to 15 minutes. Log in again after expiry. Individual revocation is unavailable.

Login and registration share a per-process bucket per direct peer IP. It permits a burst of 20 and replenishes one request every three seconds. Exhaustion returns 429. Restarting resets buckets. Clients behind a proxy may share a bucket because X-Forwarded-For is ignored.

## Administrator

After migration use the [Compose command](../README.md) or run `go run ./cmd/admin admin@example.org` with DATABASE_URL set. The command reads a hidden terminal password or the first line of stdin and prints the new UUID. It cannot promote an existing user. A dedicated database role needs INSERT on users(email, password_hash, role) and SELECT on users(id, email, role). See scripts/grants.sql for API privileges.
