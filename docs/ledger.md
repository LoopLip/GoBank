# Ledger storage

An operation references its initiator and two distinct accounts. Only a reversal references an original operation. A unique constraint prevents a second reference. Entries reference an operation and an account, with a unique pair and a nonzero signed delta. scripts/grants.sql permits the application to read and append history. The table owner retains broader privileges.

Operation.Entries produces opposite deltas. Operation.Balances validates account identities, types, currency and both resulting bounds before addition. Transfers and reversals use two user accounts. A top-up debits the system account.

AppendOperation takes pgx.Tx and inserts the operation and both entries with a shared timestamp in one SQL statement. Ledger.Post also updates the two balances. The caller must lock accounts first and commit the key and posting together.

Row constraints alone cannot guarantee exactly two entries or equality between balances and ledger sums. [Reconciliation](financial-invariants.md) checks cross-row invariants on a single snapshot. PostgreSQL can sum BIGINT values as numeric without narrowing aggregate results to int64.
