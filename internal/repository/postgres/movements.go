package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/LoopLip/GoBank/internal/domain"
)

// Ledger uses only the transaction supplied by the caller.
type Ledger struct{}

// LockPair always acquires locks in UUID order, then restores payment direction.
func (Ledger) LockPair(ctx context.Context, tx pgx.Tx, source, destination string) (domain.Account, domain.Account, time.Time, error) {
	const query = `
 SELECT id, coalesce(user_id::text,''), account_type, currency, balance, created_at, updated_at
 FROM accounts
 WHERE id IN ($1,$2)
 ORDER BY id FOR UPDATE`
	var a, b domain.Account
	var at time.Time
	rows, err := tx.Query(ctx, query, source, destination)
	if err != nil {
		return a, b, at, fmt.Errorf("lock accounts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		account, err := scanAccount(rows)
		if err != nil {
			return a, b, at, err
		}
		if account.ID == source {
			a = account
		} else if account.ID == destination {
			b = account
		}
	}
	if err := rows.Err(); err != nil {
		return a, b, at, fmt.Errorf("read locked accounts: %w", err)
	}
	if a.ID == "" || b.ID == "" {
		return a, b, at, domain.ErrAccountMissing
	}
	// now() would return the transaction start, possibly before a long lock wait.
	if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&at); err != nil {
		return a, b, at, fmt.Errorf("read operation time: %w", err)
	}
	return a, b, at.UTC(), nil
}

// Post requires both locks. Match the old balances against the computed
// results so a stale calculation cannot silently overwrite a different value.
func (Ledger) Post(ctx context.Context, tx pgx.Tx, op domain.Operation, sourceAfter, destinationAfter int64) error {
	if err := AppendOperation(ctx, tx, op); err != nil {
		return err
	}
	const query = `
 UPDATE accounts AS a
 SET balance = changes.balance_after, updated_at = $6
 FROM (VALUES
     ($1::uuid, $3::bigint, -($5::bigint)),
     ($2::uuid, $4::bigint, $5::bigint)
 ) AS changes(id, balance_after, delta)
 WHERE a.id = changes.id AND a.balance + changes.delta = changes.balance_after`
	tag, err := tx.Exec(ctx, query, op.SourceAccountID, op.DestinationAccountID, sourceAfter, destinationAfter, op.Amount, op.CreatedAt)
	if err != nil {
		return fmt.Errorf("update account balances: %w", err)
	}
	if tag.RowsAffected() != 2 {
		return fmt.Errorf("expected two balance updates, got %d", tag.RowsAffected())
	}
	return nil
}
