//go:build integration

package integration

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/database"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
	"github.com/LoopLip/GoBank/internal/service"
)

func simultaneous(n int, fn func(int) error) []error {
	var ready, done sync.WaitGroup
	ready.Add(n)
	gate := make(chan struct{})
	results := make([]error, n)
	for i := range n {
		done.Go(func() {
			ready.Done()
			<-gate
			results[i] = fn(i)
		})
	}
	ready.Wait()
	close(gate)
	done.Wait()
	return results
}

func TestConcurrentDebits(t *testing.T) {
	ctx := t.Context()
	owner := testPool(t)
	pool := applicationPool(t, owner)
	other, err := pgxpool.NewWithConfig(ctx, pool.Config())
	check(t, err)
	defer other.Close()
	runner := database.NewRunner(pool, 15*time.Second, 0)
	ledger := postgres.Ledger{}
	policy := domain.TransferLimits{MinAmount: 1, MaxAmount: domain.MaxAmount, DailyLimit: 500000000}
	senders := []*service.Transfers{
		service.NewTransfers(runner, ledger, policy),
		service.NewTransfers(database.NewRunner(other, 15*time.Second, 0), ledger, policy),
	}
	admin := service.NewAdminMovements(runner, ledger)
	root, err := postgres.NewUsers(owner).InsertAdmin(ctx, "admin@example.org", "fixture")
	check(t, err)
	users := postgres.NewUsers(pool)
	store := postgres.NewAccounts(pool)
	create := func(email string) domain.Account {
		u, err := users.Insert(ctx, email, "fixture")
		check(t, err)
		a, err := store.Open(ctx, u.ID)
		check(t, err)
		return a
	}
	source := create("source@example.org")
	receivers := make([]domain.Account, 5)
	for i := range receivers {
		receivers[i] = create(fmt.Sprintf("receiver%d@example.org", i))
	}
	_, err = admin.TopUp(ctx, root.ID, source.ID, 10000, "seed")
	check(t, err)
	results := simultaneous(100, func(i int) error {
		_, err := senders[i%2].Transfer(ctx, source.UserID, source.ID, receivers[i%5].ID, 1000, fmt.Sprintf("debit-%d", i))
		return err
	})
	success, insufficient := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, domain.ErrInsufficientFunds):
			insufficient++
		default:
			t.Fatal(err)
		}
	}
	if success != 10 || insufficient != 90 {
		t.Fatalf("success=%d insufficient=%d", success, insufficient)
	}
	var balance, received, operations, entries int64
	check(t, pool.QueryRow(ctx, `SELECT
 (SELECT balance FROM accounts WHERE id=$1),
 (SELECT sum(balance) FROM accounts WHERE account_type='user' AND id<>$1),
 (SELECT count(*) FROM operations WHERE operation_type='transfer'),
 (SELECT count(*) FROM ledger_entries e JOIN operations o ON o.id=e.operation_id WHERE o.operation_type='transfer')`, source.ID).Scan(&balance, &received, &operations, &entries))
	t.Logf("success=%d insufficient=%d source=%d received=%d transfers=%d entries=%d", success, insufficient, balance, received, operations, entries)
	if balance != 0 || received != 10000 || operations != 10 || entries != 20 {
		t.Fatal("unexpected debit totals")
	}
	assertConsistent(t, pool)

	// Each side can cover every outgoing request even if it runs first.
	left, right := receivers[0], receivers[1]
	for _, a := range []domain.Account{left, right} {
		_, err = admin.TopUp(ctx, root.ID, a.ID, 1000, "seed-"+a.ID)
		check(t, err)
	}
	beforeLeft, err := store.Owned(ctx, left.UserID, left.ID)
	check(t, err)
	beforeRight, err := store.Owned(ctx, right.UserID, right.ID)
	check(t, err)
	for _, err := range simultaneous(40, func(i int) error {
		from, to := left, right
		if i%2 != 0 {
			from, to = to, from
		}
		_, err := senders[i%2].Transfer(ctx, from.UserID, from.ID, to.ID, 50, fmt.Sprintf("opposite-%d", i))
		return err
	}) {
		check(t, err)
	}
	for _, a := range []domain.Account{beforeLeft, beforeRight} {
		after, err := store.Owned(ctx, a.UserID, a.ID)
		check(t, err)
		if after.Balance != a.Balance {
			t.Fatal("opposing transfers did not cancel")
		}
	}
	check(t, pool.QueryRow(ctx, "SELECT count(*) FROM operations WHERE operation_type='transfer'").Scan(&operations))
	if operations != 50 {
		t.Fatal(operations)
	}
	assertConsistent(t, other)
}

func TestSnapshotIsolation(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	for _, level := range []pgx.TxIsoLevel{pgx.ReadCommitted, pgx.RepeatableRead} {
		t.Run(string(level), func(t *testing.T) {
			tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: level, AccessMode: pgx.ReadOnly})
			check(t, err)
			defer func() { _ = tx.Rollback(ctx) }()
			read := func() int {
				var count int
				check(t, tx.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&count))
				return count
			}
			before := read()
			_, err = pool.Exec(ctx, "INSERT INTO users(email,password_hash) VALUES ($1,'fixture')", fmt.Sprintf("u%d@example.org", before))
			check(t, err)
			expected := before
			if level == pgx.ReadCommitted {
				expected++
			}
			if got := read(); got != expected {
				t.Fatalf("second read=%d want %d", got, expected)
			}
			_, err = tx.Exec(ctx, "UPDATE accounts SET balance=balance")
			state(t, err, "25006")
		})
	}
}
