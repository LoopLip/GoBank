# Transfers and history

POST /api/v1/transfers requires a Bearer token, Idempotency-Key and JSON source_account_id, destination_account_id and amount in integer RUB kopecks. The token determines the actor. The response exposes amount_kopecks. See the [request example](../README.md).

## Idempotency

Use one key matching `^[A-Za-z0-9._-]{1,128}$` per logical command. The versioned SHA-256 transfer fingerprint covers actor, type, currency, account UUIDs and amount encoded in big-endian order. JSON formatting is irrelevant.

```mermaid
flowchart TD
  Start[Reserve actor + type + key] --> Insert{Inserted?}
  Insert -->|Yes| Apply[Validate and post]
  Apply -->|Commit| Created[201 Created]
  Apply -->|Rollback| Free[Release reservation]
  Insert -->|No| Lookup[Read committed operation in next statement]
  Lookup --> Same{Matching fingerprint?}
  Same -->|Yes| Replay[200 Original operation]
  Same -->|No| Conflict[409 IDEMPOTENCY_CONFLICT]
```

INSERT ON CONFLICT DO NOTHING may wait for a competing transaction. The deferred foreign key allows the reservation to reference a preallocated operation UUID before posting. Only success persists the reservation.

## Usage and visibility

GET /api/v1/accounts/{id}/limits returns per-transfer bounds, daily allowance, spent, remaining and resets_at. Defaults are 1 to 100,000,000 per transfer and 500,000,000 per source account per UTC day. Configure all instances identically. Only committed outgoing transfers count, including transfers between one's own accounts. Reversal leaves usage unchanged. Excess spending returns 409 TRANSFER_LIMIT_EXCEEDED.

GET /api/v1/operations lists participant operations once each. GET /api/v1/transfers restricts results to transfers. Append /{id} for details. GET /api/v1/accounts/{id}/statement exposes signed amount_delta_kopecks per entry. Inaccessible resources return 404.

Filter history and statements by type (transfer, top_up or reversal), from inclusive and to exclusive in RFC 3339 with up to microsecond precision. Only transfer is valid for /transfers. Example for January UTC is `/api/v1/operations?from=2026-01-01T00:00:00Z&to=2026-02-01T00:00:00Z`.

Administrators can query /api/v1/admin/users, /accounts and /operations under the same admin prefix, plus individual operations by UUID. Lists use descending creation time and UUID. limit defaults to 20 (1–100), offset to 0. Concurrent inserts can shift pages.
