-- +goose Up
CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL UNIQUE CHECK (email = lower(btrim(email)) AND email <> ''),
    password_hash text NOT NULL CHECK (password_hash <> ''),
    role text NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE accounts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid REFERENCES users(id),
    account_type text NOT NULL DEFAULT 'user',
    currency text NOT NULL DEFAULT 'RUB' CHECK (currency = 'RUB'),
    balance bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (
        (account_type = 'user' AND user_id IS NOT NULL AND balance BETWEEN 0 AND 1000000000000)
        OR (account_type = 'system' AND user_id IS NULL
            AND balance BETWEEN -1000000000000000 AND 1000000000000000)
    )
);

CREATE UNIQUE INDEX accounts_single_system ON accounts (account_type) WHERE account_type = 'system';
CREATE INDEX accounts_owner_history ON accounts (user_id, created_at DESC, id DESC);
INSERT INTO accounts (account_type) VALUES ('system');

-- +goose Down
-- Destructive: drops all accounts and users.
DROP TABLE accounts;
DROP TABLE users;
