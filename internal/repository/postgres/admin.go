package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/LoopLip/GoBank/internal/domain"
)

func (Ledger) IsAdmin(ctx context.Context, tx pgx.Tx, id string) (bool, error) {
	var allowed bool
	err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND role='admin')", id).Scan(&allowed)
	return allowed, err
}

func (Ledger) SystemAccount(ctx context.Context, tx pgx.Tx) (string, error) {
	var id string
	err := tx.QueryRow(ctx, "SELECT id FROM accounts WHERE account_type='system'").Scan(&id)
	return id, err
}

func (Ledger) LockOriginal(ctx context.Context, tx pgx.Tx, id string) (domain.Operation, bool, error) {
	// Serialize reversals without granting UPDATE on immutable operations.
	// A hash collision only makes unrelated reversals wait for each other.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1::text,0))", id); err != nil {
		return domain.Operation{}, false, fmt.Errorf("lock original: %w", err)
	}
	// Read on a fresh snapshot after the lock wait.
	const query = `
 SELECT o.id,o.operation_type,o.source_account_id,o.destination_account_id,
        o.amount,o.currency,o.initiated_by,o.created_at,
        EXISTS(SELECT 1 FROM operations r WHERE r.original_operation_id=o.id)
 FROM operations o WHERE o.id=$1`
	var op domain.Operation
	var reversed bool
	err := tx.QueryRow(ctx, query, id).Scan(&op.ID, &op.Type, &op.SourceAccountID, &op.DestinationAccountID,
		&op.Amount, &op.Currency, &op.InitiatedBy, &op.CreatedAt, &reversed)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Operation{}, false, domain.ErrOperationMissing
	}
	if err != nil {
		return domain.Operation{}, false, fmt.Errorf("read original: %w", err)
	}
	return op, reversed, nil
}
