-- Run as the table owner after migrations. gobank_app must be a separate non-owner role.
GRANT USAGE ON SCHEMA public TO gobank_app;
GRANT SELECT ON users, accounts, operations, ledger_entries, idempotency_keys TO gobank_app;
GRANT INSERT (email, password_hash) ON users TO gobank_app;
GRANT INSERT (user_id) ON accounts TO gobank_app;
GRANT UPDATE (balance, updated_at) ON accounts TO gobank_app;
GRANT INSERT ON operations, ledger_entries, idempotency_keys TO gobank_app;
