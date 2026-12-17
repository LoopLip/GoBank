# Local infrastructure

Follow the [setup instructions](../README.md). Compose reads .env automatically. Native commands use the process environment and need DATABASE_URL for database access. PostgreSQL is internal to Compose. The migration service runs as database owner. With APP_DB_PASSWORD configured, migrate up creates gobank_app if missing and applies scripts/grants.sql. The API connects as gobank_app. Changing .env does not rotate existing volume credentials for PostgreSQL or Grafana.

| Command | Effect |
|---|---|
| make docker-up | Build, migrate and wait for API readiness on HTTP_PORT (8080) |
| make docs-up | Also serve Swagger UI on SWAGGER_PORT (8081) and proxy requests to the API |
| make monitoring-up | Include Prometheus on PROMETHEUS_PORT (9090) and Grafana on GRAFANA_PORT (3000) |
| make docker-down | Remove stack containers and retain named volumes |
| make demo | Create a fresh admin, two users, two accounts, funding and a transfer |
| make smoke | Use random credentials and a dynamic port in an isolated project, then remove its containers and volumes |

Both scripts need Node.js 24. Smoke also checks replay, history, both statements, reversal, balances and reconciliation.

## Metrics

Prometheus scrapes /metrics every five seconds. The GoBank dashboard shows throughput, errors, HTTP and transaction p95, operations, retries and PostgreSQL errors. Rate graphs require at least two samples. Labels use route templates and bounded codes. Never expose unauthenticated metrics or Prometheus publicly. Published ports bind to loopback.

gobank_operations_total counts created, replay and failed command outcomes by type. Inspect gobank_http_errors_total by code for INSUFFICIENT_FUNDS, TRANSFER_LIMIT_EXCEEDED and IDEMPOTENCY_CONFLICT. Transaction metrics cover Runner write attempts. gobank_postgres_errors_total counts SQLSTATE errors. Counters reset on process restart. Use reconciliation for financial checks.
