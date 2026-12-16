//go:build integration

package integration

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/LoopLip/GoBank/internal/config"
	"github.com/LoopLip/GoBank/internal/database"
	"github.com/LoopLip/GoBank/internal/handler"
)

const image = "postgres@sha256:266d3c257594e195b309ae9d1805e54c788f1d7b375f56bf6c367aac6c917e7b"

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func state(t *testing.T, err error, code string) {
	t.Helper()
	var e *pgconn.PgError
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("expected SQLSTATE %s, got %v", code, err)
	}
}

func testPool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	container, err := postgres.Run(ctx, image, postgres.WithPassword(rand.Text()), postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, container)
	check(t, err)
	url, err := container.ConnectionString(ctx, "sslmode=disable")
	check(t, err)
	pool, err := database.Open(ctx, config.Database{URL: url, MaxConns: 4, MaxLifetime: time.Hour, MaxIdleTime: time.Minute})
	check(t, err)
	t.Cleanup(pool.Close)
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../migrations"))
	check(t, err)
	applied, err := provider.Up(ctx)
	check(t, err)
	if len(applied) == 0 {
		t.Fatal("no migrations")
	}
	for range applied {
		_, err = provider.Down(ctx)
		check(t, err)
	}
	_, err = provider.Up(ctx)
	check(t, err)
	return pool
}

func TestDatabase(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	w := httptest.NewRecorder()
	handler.Router(slog.Default(), time.Second, pool.Ping).ServeHTTP(w, httptest.NewRequest("GET", "/health/ready", nil))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	var count int
	check(t, pool.QueryRow(ctx, "SELECT count(*) FROM accounts WHERE account_type='system' AND balance=0 AND user_id IS NULL").Scan(&count))
	if count != 1 {
		t.Fatal("missing system account")
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := pool.Exec(ctx, query, args...)
		check(t, err)
	}
	exec("CREATE ROLE gobank_app")
	grants, err := os.ReadFile("../../scripts/grants.sql")
	check(t, err)
	exec(string(grants))
	var user, a, b, op string
	check(t, pool.QueryRow(ctx, "INSERT INTO users(email,password_hash) VALUES ('a@example.org','test') RETURNING id").Scan(&user))
	for _, id := range []*string{&a, &b} {
		check(t, pool.QueryRow(ctx, "INSERT INTO accounts(user_id) VALUES ($1) RETURNING id", user).Scan(id))
	}
	const operation = "INSERT INTO operations(operation_type,source_account_id,destination_account_id,amount,initiated_by,original_operation_id) VALUES ($1,$2,$3,$4,$5,$6)"
	check(t, pool.QueryRow(ctx, operation+" RETURNING id", "transfer", a, b, 1, user, nil).Scan(&op))
	exec(operation, "reversal", b, a, 1, user, op)
	const entry = "INSERT INTO ledger_entries(operation_id,account_id,amount_delta) VALUES ($1,$2,$3)"
	exec(entry, op, a, -1)
	const key = "INSERT INTO idempotency_keys(actor_id,operation_type,idempotency_key,request_fingerprint,operation_id) VALUES ($1,'transfer',$2,decode(repeat('00',32),'hex'),$3)"
	exec(key, user, "key", op)
	for _, tc := range []struct {
		name, code, sql string
		args            []any
	}{
		{"email", "23505", "INSERT INTO users(email,password_hash) VALUES ('a@example.org','test')", nil},
		{"normalized", "23514", "UPDATE users SET email=' A@example.org'", nil},
		{"role", "23514", "UPDATE users SET role='root'", nil},
		{"system", "23505", "INSERT INTO accounts(account_type) VALUES ('system')", nil},
		{"owner", "23514", "INSERT INTO accounts DEFAULT VALUES", nil},
		{"foreign", "23503", "INSERT INTO accounts(user_id) VALUES(gen_random_uuid())", nil},
		{"negative", "23514", "UPDATE accounts SET balance=-1 WHERE id=$1", []any{a}},
		{"maximum", "23514", "UPDATE accounts SET balance=1000000000001 WHERE id=$1", []any{a}},
		{"system_floor", "23514", "UPDATE accounts SET balance=-1000000000000001 WHERE account_type='system'", nil},
		{"currency", "23514", "UPDATE accounts SET currency='USD'", nil},
		{"same", "23514", operation, []any{"transfer", a, a, 1, user, nil}},
		{"zero", "23514", operation, []any{"transfer", a, b, 0, user, nil}},
		{"large", "23514", operation, []any{"transfer", a, b, 100000001, user, nil}},
		{"type", "23514", operation, []any{"other", a, b, 1, user, nil}},
		{"original", "23514", operation, []any{"reversal", b, a, 1, user, nil}},
		{"duplicate_reversal", "23505", operation, []any{"reversal", b, a, 1, user, op}},
		{"zero_entry", "23514", entry, []any{op, b, 0}},
		{"duplicate_entry", "23505", entry, []any{op, a, -1}},
		{"duplicate_key", "23505", key, []any{user, "key", a}},
		{"format", "23514", key, []any{user, "bad key", a}},
		{"history", "23503", "DELETE FROM accounts WHERE id=$1", []any{a}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, tc.sql, tc.args...)
			state(t, err, tc.code)
		})
	}
	runner := database.NewRunner(pool, 3*time.Second, 2)
	t.Run("application_permissions", func(t *testing.T) {
		err := runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "SET LOCAL ROLE gobank_app")
			check(t, err)
			var source, target, id string
			check(t, tx.QueryRow(ctx, "INSERT INTO accounts(user_id) VALUES ($1) RETURNING id", user).Scan(&target))
			check(t, tx.QueryRow(ctx, "SELECT id FROM accounts WHERE account_type='system'").Scan(&source))
			_, err = tx.Exec(ctx, "SELECT id FROM accounts WHERE id IN ($1,$2) ORDER BY id FOR UPDATE", source, target)
			check(t, err)
			check(t, tx.QueryRow(ctx, "SELECT gen_random_uuid()").Scan(&id))
			_, err = tx.Exec(ctx, `INSERT INTO idempotency_keys(actor_id,operation_type,idempotency_key,request_fingerprint,operation_id)
				VALUES ($1,'top_up','fund',decode(repeat('00',32),'hex'),$2)`, user, id)
			check(t, err)
			_, err = tx.Exec(ctx, `INSERT INTO operations(id,operation_type,source_account_id,destination_account_id,amount,initiated_by)
				VALUES ($1,'top_up',$2,$3,1,$4)`, id, source, target, user)
			check(t, err)
			for account, delta := range map[string]int{source: -1, target: 1} {
				_, err = tx.Exec(ctx, entry, id, account, delta)
				check(t, err)
				_, err = tx.Exec(ctx, "UPDATE accounts SET balance=balance+$1,updated_at=now() WHERE id=$2", delta, account)
				check(t, err)
			}
			return nil
		})
		check(t, err)
	})
	for _, query := range []string{"DELETE FROM operations", "UPDATE ledger_entries SET amount_delta=2", "TRUNCATE idempotency_keys", "UPDATE accounts SET user_id=NULL"} {
		err := runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE gobank_app"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, query)
			return err
		})
		state(t, err, "42501")
	}
	err = runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, key, user, "orphan", a)
		check(t, err)
		return nil
	})
	state(t, err, "23503")
	check(t, pool.QueryRow(ctx, "SELECT count(*) FROM idempotency_keys WHERE idempotency_key='orphan'").Scan(&count))
	if count != 0 {
		t.Fatal("orphan persisted")
	}
	testTransactions(t, pool, runner)
}

func testTransactions(t *testing.T, pool *pgxpool.Pool, runner *database.Runner) {
	ctx := t.Context()
	_, err := pool.Exec(ctx, "CREATE TABLE attempts (n int)")
	check(t, err)
	for _, code := range []string{"40001", "40P01"} {
		calls := 0
		err = runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
			calls++
			_, err := tx.Exec(ctx, "INSERT INTO attempts VALUES (1)")
			if err != nil {
				return err
			}
			if calls < 3 {
				_, err = tx.Exec(ctx, "DO $$ BEGIN RAISE EXCEPTION 'abort' USING ERRCODE = '"+code+"'; END $$")
			}
			return err
		})
		check(t, err)
		if calls != 3 {
			t.Fatal(calls)
		}
	}
	rejected := errors.New("rejected")
	calls := 0
	err = runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
		calls++
		_, err := tx.Exec(ctx, "INSERT INTO attempts VALUES (2)")
		check(t, err)
		return rejected
	})
	if !errors.Is(err, rejected) || calls != 1 {
		t.Fatal("business error retried")
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	err = runner.Write(child, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO attempts VALUES (3)")
		cancel()
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var count int
	check(t, pool.QueryRow(ctx, "SELECT count(*) FROM attempts").Scan(&count))
	if count != 2 {
		t.Fatalf("persisted %d attempts", count)
	}
}
