package postgres

import (
	"bytes"
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/LoopLip/GoBank/internal/domain"
)

// Reserve returns nil for a new key. The deferred FK requires posting its
// operation before commit. A conflicting insert waits for the other writer.
func (Ledger) Reserve(ctx context.Context, tx pgx.Tx, r domain.Reservation) (*domain.Operation, error) {
	const insert = `
 INSERT INTO idempotency_keys
     (actor_id,operation_type,idempotency_key,request_fingerprint,operation_id)
 VALUES ($1,$2,$3,$4,$5)
 ON CONFLICT (actor_id,operation_type,idempotency_key) DO NOTHING`
	tag, err := tx.Exec(ctx, insert, r.ActorID, r.Type, r.Key, r.Fingerprint[:], r.OperationID)
	if err != nil {
		return nil, fmt.Errorf("reserve operation: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil, nil
	}

	// A separate statement gets a fresh READ COMMITTED snapshot after the wait.
	const lookup = `
 SELECT k.request_fingerprint,o.id,o.operation_type,o.source_account_id,
        o.destination_account_id,o.amount,o.currency,o.initiated_by,
        coalesce(o.original_operation_id::text,''),o.created_at
 FROM idempotency_keys k
 JOIN operations o ON o.id=k.operation_id AND o.initiated_by=k.actor_id
                  AND o.operation_type=k.operation_type
 WHERE k.actor_id=$1 AND k.operation_type=$2 AND k.idempotency_key=$3`
	var fingerprint []byte
	var op domain.Operation
	err = tx.QueryRow(ctx, lookup, r.ActorID, r.Type, r.Key).Scan(&fingerprint, &op.ID, &op.Type,
		&op.SourceAccountID, &op.DestinationAccountID, &op.Amount, &op.Currency, &op.InitiatedBy,
		&op.OriginalOperationID, &op.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("read reserved operation: %w", err)
	}
	if !bytes.Equal(fingerprint, r.Fingerprint[:]) {
		return nil, domain.ErrIdempotencyConflict
	}
	op.CreatedAt = op.CreatedAt.UTC()
	return &op, nil
}
