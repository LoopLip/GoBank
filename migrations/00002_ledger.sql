-- +goose Up
CREATE TABLE operations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_type text NOT NULL CHECK (operation_type IN ('transfer', 'top_up', 'reversal')),
    source_account_id uuid NOT NULL REFERENCES accounts(id),
    destination_account_id uuid NOT NULL REFERENCES accounts(id),
    amount bigint NOT NULL CHECK (amount BETWEEN 1 AND 100000000),
    currency text NOT NULL DEFAULT 'RUB' CHECK (currency = 'RUB'),
    initiated_by uuid NOT NULL REFERENCES users(id),
    original_operation_id uuid UNIQUE REFERENCES operations(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (source_account_id <> destination_account_id),
    CHECK ((operation_type = 'reversal') = (original_operation_id IS NOT NULL)),
    CHECK (original_operation_id <> id)
);

CREATE INDEX operations_outgoing ON operations (source_account_id, created_at DESC, id DESC);
CREATE INDEX operations_incoming ON operations (destination_account_id, created_at DESC, id DESC);
CREATE INDEX operations_history ON operations (created_at DESC, id DESC);

CREATE TABLE ledger_entries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    operation_id uuid NOT NULL REFERENCES operations(id),
    account_id uuid NOT NULL REFERENCES accounts(id),
    amount_delta bigint NOT NULL CHECK (amount_delta <> 0 AND amount_delta BETWEEN -100000000 AND 100000000),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (operation_id, account_id)
);

CREATE INDEX entries_history ON ledger_entries (account_id, created_at DESC, id DESC);

CREATE TABLE idempotency_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    actor_id uuid NOT NULL REFERENCES users(id),
    operation_type text NOT NULL CHECK (operation_type IN ('transfer', 'top_up', 'reversal')),
    idempotency_key text NOT NULL CHECK (idempotency_key COLLATE "C" ~ '^[A-Za-z0-9._-]{1,128}$'),
    request_fingerprint bytea NOT NULL CHECK (octet_length(request_fingerprint) = 32),
    -- Reserve the operation UUID before locking accounts, then validate at commit.
    operation_id uuid NOT NULL UNIQUE REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (actor_id, operation_type, idempotency_key)
);

-- +goose Down
-- Destructive: drops the financial history.
DROP TABLE idempotency_keys;
DROP TABLE ledger_entries;
DROP TABLE operations;
