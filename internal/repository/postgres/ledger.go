package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/LoopLip/GoBank/internal/domain"
)

// AppendOperation writes only the journal. The caller must update the locked
// accounts in the same transaction and roll back on any error.
func AppendOperation(ctx context.Context, tx pgx.Tx, op domain.Operation) error {
	pair, err := op.Entries()
	if err != nil {
		return err
	}
	var original any
	if op.OriginalOperationID != "" {
		original = op.OriginalOperationID
	}

	const query = `
 WITH recorded AS (
     INSERT INTO operations (
         id, operation_type, source_account_id, destination_account_id,
         amount, currency, initiated_by, original_operation_id, created_at
     ) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
     RETURNING id, source_account_id, destination_account_id, created_at
 )
 INSERT INTO ledger_entries (operation_id, account_id, amount_delta, created_at)
 SELECT r.id, e.account_id, e.delta, r.created_at
 FROM recorded r
 CROSS JOIN LATERAL (VALUES
     (r.source_account_id, $10::bigint),
     (r.destination_account_id, $11::bigint)
 ) AS e(account_id, delta)`
	tag, err := tx.Exec(ctx, query, op.ID, op.Type, op.SourceAccountID, op.DestinationAccountID,
		op.Amount, op.Currency, op.InitiatedBy, original, op.CreatedAt, pair[0].AmountDelta, pair[1].AmountDelta)
	if err != nil {
		return fmt.Errorf("append ledger operation: %w", err)
	}
	if tag.RowsAffected() != 2 {
		return fmt.Errorf("expected two ledger entries, inserted %d", tag.RowsAffected())
	}
	return nil
}
