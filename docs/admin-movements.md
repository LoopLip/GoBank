# Administrative movements

Both routes require an admin Bearer token and one [Idempotency-Key](transfers.md). The service also checks the administrator role in PostgreSQL. Creation returns 201 and replay returns 200 with the original operation. A changed request under the same scoped key returns 409 IDEMPOTENCY_CONFLICT.

POST /api/v1/admin/accounts/{id}/top-ups accepts `{"amount":10000}` for 100 RUB. The server selects the system source. The fingerprint includes the destination and amount. The system debit and user credit commit together.

POST /api/v1/admin/transfers/{id}/reversal accepts an empty body or `{}`. Supply only the original transfer UUID in the path. The service derives the full amount and opposite direction from the original record.

```mermaid
flowchart TD
  New[New key reserved] --> Lock[Transaction advisory lock on hash of transfer ID]
  Lock --> Read[Read original and check previous reversal on fresh snapshot]
  Read -->|Eligible| Pair[Lock accounts by UUID]
  Pair --> Funds{Balances valid?}
  Funds -->|Yes| Post[Append reverse posting with original_operation_id]
  Post --> Commit[Commit both balances and key]
  Read -->|Ineligible| Abort[Rollback]
  Funds -->|No| Abort
```

A unique original_operation_id also protects against duplicate reversals. The original entries remain intact.

| HTTP 409 code | Reason |
|---|---|
| REVERSAL_NOT_ALLOWED | Original is a top-up or reversal |
| REVERSAL_ALREADY_EXISTS | Another command reversed this transfer |
| INSUFFICIENT_FUNDS | Recipient cannot repay the full amount |
| BALANCE_LIMIT_EXCEEDED | A resulting balance would exceed its bounds |

Rollback frees the key. After funding the recipient, retry with the same key. If a response is lost, preserve both key and payload.
