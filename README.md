# GoBank

GoBank is a local Go API for exploring concurrent transfers and double-entry accounting with simulated RUB funds. Users register, open accounts, transfer funds and read statements. Administrators fund accounts, inspect history, reverse transfers and check the ledger.

## Start locally

Use Docker Compose v2 with Linux containers, GNU Make and Node.js 24 for the scripts. Copy `.env.example` to `.env`. Generate four distinct values for POSTGRES_PASSWORD, APP_DB_PASSWORD, JWT_SECRET and GRAFANA_PASSWORD by running this command once per value.

```sh
node -p "require('node:crypto').randomBytes(32).toString('hex')"
```

Keep .env out of Git. Leave DATABASE_URL empty for Compose. Start the stack and create a new administrator. Enter a password at the prompt.

```sh
make docs-up
curl http://127.0.0.1:8080/health/ready
docker compose run --rm --no-deps migrations admin admin@example.org
```

Use `make docker-up` for the API without Swagger UI. `make demo` adds fresh sample users, accounts, a top-up and a transfer. Stop with `make docker-down` to retain data.

## Try a transfer

Open [Swagger UI](http://127.0.0.1:8081/) or import the [OpenAPI contract](api/openapi.yaml). Paths below use /api/v1. Use **Try it out** and **Execute** for each request.

1. POST /auth/register with a new email and password. POST /auth/login with the same body. Paste access_token into **Authorize**.
2. POST /accounts twice with `{}`. Save the two returned IDs as A and B.
3. Switch to the admin token via /auth/login and **Authorize**. POST /admin/accounts/{id}/top-ups for A with `{"amount":10000}` and Idempotency-Key `fund-1`.
4. Switch back to the user token. Replace A and B below with their UUIDs. Send the request twice. Expect 201 then 200 with the same operation ID.
5. GET /accounts/{id}/statement for B. Look for a delta of 2500 kopecks. As admin, POST /admin/transfers/{id}/reversal with the transfer ID, `{}` and a fresh key. Check both balances again.

```sh
curl -X POST http://127.0.0.1:8080/api/v1/transfers \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: send-1' \
  -d '{"source_account_id":"A","destination_account_id":"B","amount":2500}'
```

## Design

Go 1.26, net/http and Chi route JSON to services. Services use pgx v5 transactions against PostgreSQL 17. Goose applies migrations. See [architecture and schema](docs/architecture.md).

- `cmd/` contains API, migration, administrator and reconciliation commands.
- `internal/` contains handlers, authentication, services, domain rules, database access, configuration and instrumentation.
- `migrations/` defines tables and indexes. `scripts/` holds grants and the demo. `tests/integration/` covers PostgreSQL and HTTP behavior.
- [Ledger rules](docs/financial-invariants.md) require opposite entries in integer kopecks. A system account funds top-ups. Each posting updates both balances atomically.
- [Concurrent transfers](docs/transactions.md) lock accounts in UUID order and check daily spend after waiting. [Idempotency](docs/transfers.md) ties a successful key to the actor, command type and request fingerprint.

## Operations and tests

Run `docker compose exec api reconcile` to compare balances and history on one snapshot. Investigate discrepancies before accepting more writes. The check never repairs records.

Run `make monitoring-up` for [Prometheus](http://127.0.0.1:9090) and [Grafana](http://127.0.0.1:3000/d/gobank) with admin and GRAFANA_PASSWORD. See [infrastructure](docs/infrastructure.md).

Use Go 1.26.12 for `make test` and `make lint`. Race checks require a supported C toolchain. Run `make test-race` and `make test-integration` with Docker available for integration tests. Run `make smoke` for a disposable end-to-end stack.

In one [local benchmark](docs/performance.md), eight clients and a 12-connection pool completed 1,136 independent transfers/s and 368 transfers/s with a shared source. Reconciliation passed after all 12 scenarios.

## Scope

Single currency and database, simulated funding, local HTTP, process-local login throttling and [short-lived tokens](docs/auth.md) without individual revocation. Hot accounts serialize writes. [Reversals](docs/admin-movements.md) require sufficient funds. There is no integration with payment networks or production deployment configuration.
