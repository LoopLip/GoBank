//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LoopLip/GoBank/internal/database"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
)

func TestLedger(t *testing.T) {
	ctx := t.Context()
	owner := testPool(t)
	pool := applicationPool(t, owner)
	runner := database.NewRunner(pool, 5*time.Second, 0)
	user, err := postgres.NewUsers(pool).Insert(ctx, "user@example.org", "fixture")
	check(t, err)
	admin, err := postgres.NewUsers(owner).InsertAdmin(ctx, "admin@example.org", "fixture")
	check(t, err)
	accounts := postgres.NewAccounts(pool)
	a, err := accounts.Open(ctx, user.ID)
	check(t, err)
	b, err := accounts.Open(ctx, user.ID)
	check(t, err)
	var system string
	check(t, pool.QueryRow(ctx, "SELECT id FROM accounts WHERE account_type='system'").Scan(&system))

	makeOp := func(kind, src, dst, actor string) domain.Operation {
		return domain.Operation{ID: uuid.NewString(), Type: kind, SourceAccountID: src, DestinationAccountID: dst,
			Amount: domain.MaxAmount, Currency: domain.RUB, InitiatedBy: actor, CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}
	}
	funding := makeOp(domain.TopUp, system, a.ID, admin.ID)
	transfer := makeOp(domain.Transfer, a.ID, b.ID, user.ID)
	reversal := makeOp(domain.Reversal, b.ID, a.ID, admin.ID)
	reversal.OriginalOperationID = transfer.ID

	// Inspect uncommitted rows, then roll back this journal-only fixture.
	rollback := errors.New("discard fixture")
	err = runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
		for _, op := range []domain.Operation{funding, transfer, reversal} {
			if err := postgres.AppendOperation(ctx, tx, op); err != nil {
				return err
			}
			const verify = `
 SELECT count(*)=2 AND count(DISTINCT e.id)=2 AND sum(e.amount_delta)=0
     AND count(*) FILTER (WHERE e.account_id=o.source_account_id AND e.amount_delta=-o.amount)=1
     AND count(*) FILTER (WHERE e.account_id=o.destination_account_id AND e.amount_delta=o.amount)=1
     AND bool_and(e.created_at=o.created_at)
 FROM operations o JOIN ledger_entries e ON e.operation_id=o.id
 WHERE o.id=$1 AND o.operation_type=$2 AND o.source_account_id=$3 AND o.destination_account_id=$4
   AND o.amount=$5 AND o.currency='RUB' AND o.initiated_by=$6 AND o.created_at=$7
   AND coalesce(o.original_operation_id::text,'')=$8`
			var valid bool
			err := tx.QueryRow(ctx, verify, op.ID, op.Type, op.SourceAccountID, op.DestinationAccountID,
				op.Amount, op.InitiatedBy, op.CreatedAt, op.OriginalOperationID).Scan(&valid)
			if err != nil {
				return err
			}
			if !valid {
				return errors.New("invalid ledger pair for " + op.Type)
			}
		}
		// Transfer and reversal cancel each other. Only funding remains.
		const totals = `
			SELECT sum(amount_delta) = 0
			   AND sum(amount_delta) FILTER (WHERE account_id=$1) = -($4::bigint)
			   AND sum(amount_delta) FILTER (WHERE account_id=$2) = $4::bigint
			   AND sum(amount_delta) FILTER (WHERE account_id=$3) = 0
			FROM ledger_entries`
		var balanced bool
		if err := tx.QueryRow(ctx, totals, system, a.ID, b.ID, funding.Amount).Scan(&balanced); err != nil {
			return err
		}
		if !balanced {
			return errors.New("unexpected account totals after reversal")
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("expected fixture rollback, got %v", err)
	}
	assertEmpty := func() {
		t.Helper()
		var empty bool
		check(t, pool.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM operations)
 AND NOT EXISTS(SELECT 1 FROM ledger_entries) AND NOT EXISTS(SELECT 1 FROM accounts WHERE balance<>0)`).Scan(&empty))
		if !empty {
			t.Fatal("partial journal persisted")
		}
	}
	assertEmpty()

	// Reject only the credit in this disposable database.
	_, err = owner.Exec(ctx, "ALTER TABLE ledger_entries ADD CONSTRAINT test_reject_credit CHECK (amount_delta < 0)")
	check(t, err)
	err = runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return postgres.AppendOperation(ctx, tx, funding)
	})
	state(t, err, "23514")
	assertEmpty()
}
