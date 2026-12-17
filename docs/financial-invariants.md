# Financial invariants

For a posted amount m, the two distinct accounts receive exactly −m and +m. Each account starts at zero and its current balance equals the sum of its signed entries. The sum across all accounts including the system account stays zero.

| Rule | Enforcement |
|---|---|
| RUB amount from 1 through 100,000,000 kopecks | Domain validation and database constraints |
| User balance from 0 through 10¹², system balance within ±10¹⁵ | Validate both results before addition and enforce bounds in PostgreSQL |
| Top-up from system to user | Administrator and account type checks |
| Transfer between user accounts | Source ownership, available funds and UTC spending limit under locks |
| One full reversal per transfer | Reversed sides, original amount and unique original reference |
| One successful command per actor, type and key | Unique reservation and fingerprint comparison |

A top-up of 500 followed by a transfer of 200 leaves the system at −500, the sender at 300 and the recipient at 200. A reversal restores 500 and 0 while preserving the original entries and daily spend.

## Independent check

Run `docker compose exec api reconcile` or GET /api/v1/admin/reconciliation. A read-only REPEATABLE READ transaction checks the ledger on one snapshot. Review the total violation count even when the sample is capped at 100. Verify entry pairs, balances, totals, reversal links and key associations against the [ledger model](ledger.md). A clean report describes that snapshot only. Privileged edits can bypass service rules.
