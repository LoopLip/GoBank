package postgres

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/domain"
)

//go:embed reconcile.sql
var reconciliationSQL string

type Reconciler struct{ pool *pgxpool.Pool }

func NewReconciler(pool *pgxpool.Pool) *Reconciler { return &Reconciler{pool} }

func (r *Reconciler) Check(ctx context.Context) (domain.Reconciliation, error) {
	report := domain.Reconciliation{Violations: []domain.Violation{}}
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, r.pool, opts, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, reconciliationSQL)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v domain.Violation
			if err := rows.Scan(&v.Invariant, &v.ObjectID, &report.Total); err != nil {
				return err
			}
			report.Violations = append(report.Violations, v)
		}
		return rows.Err()
	})
	if err != nil {
		return domain.Reconciliation{}, fmt.Errorf("reconcile ledger: %w", err)
	}
	report.Consistent = report.Total == 0
	return report, nil
}
