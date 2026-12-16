package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/domain"
)

type History struct{ pool *pgxpool.Pool }

func NewHistory(pool *pgxpool.Pool) *History { return &History{pool} }

const spentSQL = `SELECT coalesce(sum(amount),0)::bigint FROM operations
 WHERE source_account_id=$1 AND operation_type='transfer'
 AND created_at >= $2 AND created_at < $3`

func (Ledger) Spent(ctx context.Context, tx pgx.Tx, source string, at time.Time) (int64, error) {
	start, end := domain.DayUTC(at)
	var spent int64
	err := tx.QueryRow(ctx, spentSQL, source, start, end).Scan(&spent)
	return spent, err
}

func (h *History) Usage(ctx context.Context, actor, id string) (int64, time.Time, error) {
	var spent int64
	var end time.Time
	// One statement fixes both the UTC day and the snapshot of posted transfers.
	const query = `WITH bounds AS (SELECT date_trunc('day',statement_timestamp(),'UTC') AS start_at)
 SELECT coalesce(sum(o.amount),0)::bigint, b.start_at+interval '24 hours'
 FROM accounts a CROSS JOIN bounds b
 LEFT JOIN operations o ON o.source_account_id=a.id AND o.operation_type='transfer'
 AND o.created_at>=b.start_at AND o.created_at<b.start_at+interval '24 hours'
 WHERE a.id=$1 AND a.user_id=$2 AND a.account_type='user' GROUP BY b.start_at`
	err := h.pool.QueryRow(ctx, query, id, actor).Scan(&spent, &end)
	if errors.Is(err, pgx.ErrNoRows) {
		err = domain.ErrAccountMissing
	}
	return spent, end.UTC(), err
}

func (h *History) Operations(ctx context.Context, actor string, admin bool, f domain.HistoryFilter) ([]domain.Operation, error) {
	const fields = `o.id,o.operation_type,o.source_account_id,o.destination_account_id,o.amount,
 o.currency,o.initiated_by,coalesce(o.original_operation_id::text,''),o.created_at
 FROM operations o `
	const filters = `
 WHERE ($1::text='' OR o.operation_type=$1)
 AND ($2::timestamptz IS NULL OR o.created_at >= $2)
 AND ($3::timestamptz IS NULL OR o.created_at < $3)
 AND ($4::text='' OR o.id=nullif($4,'')::uuid)
 ORDER BY o.created_at DESC,o.id DESC LIMIT $5 OFFSET $6`
	args := []any{f.Type, f.From, f.To, f.ID, f.Limit, f.Offset}
	query := "SELECT " + fields + filters
	if !admin {
		// Start at the owner's accounts. DISTINCT collapses both sides of
		// a transfer between two accounts belonging to the same user.
		query = "SELECT DISTINCT " + fields + `
 JOIN accounts a ON a.user_id=$7 AND
 (a.id=o.source_account_id OR a.id=o.destination_account_id)` + filters
		args = append(args, actor)
	}
	rows, err := h.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.Operation])
}

func (h *History) Statement(ctx context.Context, actor, id string, f domain.HistoryFilter) ([]domain.StatementEntry, error) {
	const query = `SELECT e.account_id,e.operation_id,o.operation_type,e.amount_delta,o.currency,e.created_at
 FROM ledger_entries e JOIN operations o ON o.id=e.operation_id
 JOIN accounts a ON a.id=e.account_id
 WHERE e.account_id=$1 AND a.user_id=$2 AND a.account_type='user'
 AND ($3::text='' OR o.operation_type=$3)
 AND ($4::timestamptz IS NULL OR e.created_at >= $4)
 AND ($5::timestamptz IS NULL OR e.created_at < $5)
 ORDER BY e.created_at DESC,e.id DESC LIMIT $6 OFFSET $7`
	rows, err := h.pool.Query(ctx, query, id, actor, f.Type, f.From, f.To, f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}
	entries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domain.StatementEntry])
	for i := range entries {
		entries[i].CreatedAt = entries[i].CreatedAt.UTC()
	}
	return entries, err
}

func (h *History) Users(ctx context.Context, limit, offset int) ([]domain.User, error) {
	rows, err := h.pool.Query(ctx, "SELECT id,email,role FROM users ORDER BY created_at DESC,id DESC LIMIT $1 OFFSET $2", limit, offset)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.User])
}

func (h *History) Accounts(ctx context.Context, limit, offset int) ([]domain.Account, error) {
	rows, err := h.pool.Query(ctx, `SELECT id,coalesce(user_id::text,''),account_type,currency,balance,created_at,updated_at
 FROM accounts ORDER BY created_at DESC,id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.Account])
}
