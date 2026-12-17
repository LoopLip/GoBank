# Architecture

```mermaid
flowchart LR
  Client --> API[Chi handlers]
  Client --> UI[Swagger UI and nginx] --> API
  API --> Services --> Domain
  Services --> Runner[Transaction runner]
  Services --> Repo[PostgreSQL repositories]
  Runner --> Pool[pgxpool]
  Repo --> DB[(PostgreSQL)]
  Pool --> DB
  Goose --> DB
  Grafana --> Prometheus -->|scrape| API
```

cmd/api wires dependencies. Handlers decode input and authenticate the caller. Services own transaction boundaries and authorization decisions. Domain methods validate postings without I/O. Repositories use the transaction supplied by the caller for writes. Cancellation propagates through contexts. Shutdown drains HTTP work before releasing database resources.

## PostgreSQL relationships

```mermaid
erDiagram
  users o|--o{ accounts : owns
  users ||--o{ operations : initiates
  accounts ||--o{ operations : source
  accounts ||--o{ operations : destination
  operations o|--o| operations : reverses
  operations ||--o{ ledger_entries : records
  accounts ||--o{ ledger_entries : receives
  users ||--o{ idempotency_keys : scopes
  operations ||--o| idempotency_keys : resolves
```

The system account has no user owner. The diagram shows database relationships. The service additionally requires exactly two entries per posting. See [constraints](ledger.md) and [transaction order](transactions.md).
