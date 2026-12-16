//go:build integration

package integration

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/database"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
	"github.com/LoopLip/GoBank/internal/service"
)

// lostAcknowledgement simulates a caller that cannot observe a successful commit.
type lostAcknowledgement struct{ service.TransactionRunner }

func (r lostAcknowledgement) Write(ctx context.Context, fn func(context.Context, pgx.Tx) error) error {
	if err := r.TransactionRunner.Write(ctx, fn); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func TestTransfers(t *testing.T) {
	ctx := t.Context()
	owner := testPool(t)
	pool := applicationPool(t, owner)
	runner := database.NewRunner(pool, 5*time.Second, 0)
	ledger := postgres.Ledger{}
	transfers := service.NewTransfers(runner, ledger, 1, domain.MaxAmount)
	users := postgres.NewUsers(pool)
	alice, err := users.Insert(ctx, "alice@example.org", "fixture")
	check(t, err)
	bob, err := users.Insert(ctx, "bob@example.org", "fixture")
	check(t, err)
	admin, err := postgres.NewUsers(owner).InsertAdmin(ctx, "admin@example.org", "fixture")
	check(t, err)
	accounts := postgres.NewAccounts(pool)
	a, err := accounts.Open(ctx, alice.ID)
	check(t, err)
	b, err := accounts.Open(ctx, bob.ID)
	check(t, err)
	c, err := accounts.Open(ctx, alice.ID)
	check(t, err)
	var system string
	check(t, pool.QueryRow(ctx, "SELECT id FROM accounts WHERE account_type='system'").Scan(&system))

	// Fund the fixture through a balanced journal entry.
	check(t, runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
		src, dst, at, err := ledger.LockPair(ctx, tx, system, a.ID)
		if err != nil {
			return err
		}
		op := domain.Operation{ID: uuid.NewString(), Type: domain.TopUp, SourceAccountID: system,
			DestinationAccountID: a.ID, Amount: 10000, Currency: domain.RUB, InitiatedBy: admin.ID, CreatedAt: at}
		x, y, err := op.Balances(src, dst)
		if err != nil {
			return err
		}
		return ledger.Post(ctx, tx, op, x, y)
	}))

	assertState := func(t *testing.T, first, second, third int64, operations int) {
		t.Helper()
		const query = `
 SELECT
   (SELECT count(*) FROM operations)=$1::bigint
   AND (SELECT count(*) FROM idempotency_keys)=$1::bigint-1
   AND NOT EXISTS (
     SELECT 1 FROM operations o LEFT JOIN idempotency_keys k
       ON k.operation_id=o.id AND k.actor_id=o.initiated_by AND k.operation_type=o.operation_type
     WHERE o.operation_type='transfer' AND k.id IS NULL
   )
   AND (SELECT count(*) FROM ledger_entries)=2*$1::bigint
   AND (SELECT sum(balance) FROM accounts)=0
   AND NOT EXISTS (
     SELECT 1 FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id
     GROUP BY a.id HAVING a.balance<>coalesce(sum(e.amount_delta),0)
   )
   AND NOT EXISTS (
     SELECT 1 FROM operations o LEFT JOIN ledger_entries e ON e.operation_id=o.id
     GROUP BY o.id HAVING count(e.id)<>2 OR sum(e.amount_delta)<>0
       OR count(*) FILTER(WHERE e.account_id=o.source_account_id AND e.amount_delta=-o.amount)<>1
       OR count(*) FILTER(WHERE e.account_id=o.destination_account_id AND e.amount_delta=o.amount)<>1
   )`
		var valid bool
		check(t, pool.QueryRow(ctx, query, operations).Scan(&valid))
		if !valid {
			t.Fatal("journal and balances disagree or unexpected operation count")
		}
		for id, want := range map[string]int64{system: -10000, a.ID: first, b.ID: second, c.ID: third} {
			var got int64
			check(t, pool.QueryRow(ctx, "SELECT balance FROM accounts WHERE id=$1", id).Scan(&got))
			if got != want {
				t.Fatalf("account %s got %d want %d", id, got, want)
			}
		}
	}
	assertState(t, 10000, 0, 0, 1)
	t.Run("both accounts locked", func(t *testing.T) {
		check(t, runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
			_, _, _, err := ledger.LockPair(ctx, tx, b.ID, a.ID)
			if err != nil {
				return err
			}
			for _, id := range []string{a.ID, b.ID} {
				// A second connection must not be able to lock either row.
				_, err := pool.Exec(ctx, "SELECT id FROM accounts WHERE id=$1 FOR UPDATE NOWAIT", id)
				state(t, err, "55P03")
			}
			return nil
		}))
	})
	op, err := transfers.Transfer(ctx, alice.ID, a.ID, b.ID, 3000, "first")
	check(t, err)
	if op.Type != domain.Transfer || op.InitiatedBy != alice.ID || op.Amount != 3000 || op.SourceAccountID != a.ID || op.DestinationAccountID != b.ID {
		t.Fatal("incorrect transfer result")
	}
	var synchronized bool
	check(t, pool.QueryRow(ctx, `SELECT count(*)=2 FROM accounts a JOIN operations o ON a.id IN (o.source_account_id,o.destination_account_id)
 WHERE o.id=$1 AND o.created_at=$2 AND a.updated_at=o.created_at`, op.ID, op.CreatedAt).Scan(&synchronized))
	if !synchronized {
		t.Fatal("operation and balances have different timestamps")
	}
	assertState(t, 7000, 3000, 0, 2)
	_, err = transfers.Transfer(ctx, alice.ID, a.ID, c.ID, 1000, "second")
	check(t, err)
	assertState(t, 6000, 3000, 1000, 3)

	for _, tc := range []struct {
		name, actor, from, to string
		amount                int64
		want                  error
	}{
		{"zero", alice.ID, a.ID, b.ID, 0, domain.ErrInvalidAmount},
		{"negative", alice.ID, a.ID, b.ID, -1, domain.ErrInvalidAmount},
		{"too large", alice.ID, a.ID, b.ID, domain.MaxAmount + 1, domain.ErrInvalidAmount},
		{"same", alice.ID, a.ID, a.ID, 1, domain.ErrSameAccount},
		{"missing source", alice.ID, uuid.NewString(), b.ID, 1, domain.ErrAccountMissing},
		{"missing target", alice.ID, a.ID, uuid.NewString(), 1, domain.ErrAccountMissing},
		{"foreign source", bob.ID, a.ID, b.ID, 1, domain.ErrAccountMissing},
		{"system source", alice.ID, system, b.ID, 1, domain.ErrAccountMissing},
		{"system target", alice.ID, a.ID, system, 1, domain.ErrAccountMissing},
		{"insufficient", alice.ID, a.ID, b.ID, 6001, domain.ErrInsufficientFunds},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := transfers.Transfer(ctx, tc.actor, tc.from, tc.to, tc.amount, "rejected")
			if !errors.Is(err, tc.want) || got != (service.MovementResult{}) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			assertState(t, 6000, 3000, 1000, 3)
		})
	}

	// The journal INSERT succeeds before this constraint rejects the UPDATE.
	_, err = owner.Exec(ctx, "ALTER TABLE accounts ADD CONSTRAINT test_reject_balance CHECK (balance<>3001)")
	check(t, err)
	failed, err := transfers.Transfer(ctx, alice.ID, a.ID, b.ID, 1, "retry")
	state(t, err, "23514")
	if failed != (service.MovementResult{}) {
		t.Fatal("returned rolled-back operation")
	}
	assertState(t, 6000, 3000, 1000, 3)
	_, err = owner.Exec(ctx, "ALTER TABLE accounts DROP CONSTRAINT test_reject_balance")
	check(t, err)

	// Opposing directions must acquire the same two locks in the same order.
	start := make(chan struct{})
	results := make(chan error, 2)
	send := func(from, to domain.Account) {
		<-start
		_, err := transfers.Transfer(ctx, from.UserID, from.ID, to.ID, 50, "shared-by-two-actors")
		results <- err
	}
	go send(a, b)
	go send(b, a)
	close(start)
	for range 2 {
		check(t, <-results)
	}
	assertState(t, 6000, 3000, 1000, 5)

	// Only one of two concurrent requests can spend the entire balance.
	start = make(chan struct{})
	for range 2 {
		go func() {
			<-start
			_, err := transfers.Transfer(ctx, alice.ID, c.ID, b.ID, 1000, uuid.NewString())
			results <- err
		}()
	}
	close(start)
	successes, declines := 0, 0
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			successes++
		case errors.Is(err, domain.ErrInsufficientFunds):
			declines++
		default:
			t.Fatal(err)
		}
	}
	if successes != 1 || declines != 1 {
		t.Fatalf("successes %d declines %d", successes, declines)
	}
	assertState(t, 6000, 4000, 0, 6)

	retry, err := transfers.Transfer(ctx, alice.ID, a.ID, b.ID, 1, "retry")
	check(t, err)
	if retry.Replayed {
		t.Fatal("failed attempt retained its key")
	}
	assertState(t, 5999, 4001, 0, 7)

	otherPool, err := pgxpool.NewWithConfig(ctx, pool.Config())
	check(t, err)
	defer otherPool.Close()
	otherRunner := database.NewRunner(otherPool, 5*time.Second, 0)
	other := service.NewTransfers(otherRunner, ledger, 1, domain.MaxAmount)
	const clients = 16
	type response struct {
		result service.MovementResult
		err    error
	}
	replies := make(chan response, clients)
	gate := make(chan struct{})
	for i := range clients {
		svc := transfers
		if i%2 == 1 {
			svc = other
		}
		go func() {
			<-gate
			result, err := svc.Transfer(ctx, alice.ID, a.ID, b.ID, 5999, "last")
			replies <- response{result, err}
		}()
	}
	close(gate)
	var original domain.Operation
	created := 0
	for range clients {
		reply := <-replies
		check(t, reply.err)
		if !reply.result.Replayed {
			created++
		}
		if original.ID == "" {
			original = reply.result.Operation
		}
		if original != reply.result.Operation {
			t.Fatal("different operations for one key")
		}
	}
	if created != 1 {
		t.Fatalf("created %d transfers", created)
	}
	assertState(t, 0, 10000, 0, 8)
	stricter := service.NewTransfers(otherRunner, ledger, 1, 10)
	replay, err := stricter.Transfer(ctx, alice.ID, a.ID, b.ID, 5999, "last")
	check(t, err)
	if !replay.Replayed || replay.Operation != original {
		t.Fatal("replay changed after limit change")
	}
	for _, input := range []struct {
		to     string
		amount int64
	}{{b.ID, 5998}, {c.ID, 5999}} {
		_, err := other.Transfer(ctx, alice.ID, a.ID, input.to, input.amount, "last")
		if !errors.Is(err, domain.ErrIdempotencyConflict) {
			t.Fatalf("expected conflict, got %v", err)
		}
	}
	assertState(t, 0, 10000, 0, 8)

	uncertain := service.NewTransfers(lostAcknowledgement{runner}, ledger, 1, domain.MaxAmount)
	unknown, err := uncertain.Transfer(ctx, bob.ID, b.ID, a.ID, 500, "lost-response")
	if !errors.Is(err, io.ErrUnexpectedEOF) || unknown != (service.MovementResult{}) {
		t.Fatal("unexpected result on missing commit acknowledgement")
	}
	assertState(t, 500, 9500, 0, 9)
	recovered, err := other.Transfer(ctx, bob.ID, b.ID, a.ID, 500, "lost-response")
	check(t, err)
	if !recovered.Replayed || recovered.Amount != 500 || recovered.ID == "" {
		t.Fatal("missing original operation after lost response")
	}
	assertState(t, 500, 9500, 0, 9)
}
