//go:build integration

package integration

import (
	"context"
	_ "embed"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
)

//go:embed testdata/performance.sql
var performanceData string

type pair struct{ actor, src, dst string }

func performanceFixture(t testing.TB) (*pgxpool.Pool, []pair) {
	t.Helper()
	ctx := t.Context()
	owner := testPool(t)
	_, err := owner.Exec(ctx, performanceData)
	check(t, err)
	for _, table := range []string{"users", "accounts", "operations", "ledger_entries", "idempotency_keys"} {
		_, err = owner.Exec(ctx, "VACUUM ANALYZE "+table)
		check(t, err)
	}
	var version string
	check(t, owner.QueryRow(ctx, "SHOW server_version").Scan(&version))
	t.Log("PostgreSQL", version)
	pairs := make([]pair, 10)
	for i := range pairs {
		p := &pairs[i]
		check(t, owner.QueryRow(ctx, `SELECT md5('user-'||n)::uuid,md5('acct-'||(2*n-1))::uuid,md5('acct-'||(2*n))::uuid FROM (SELECT $1::integer AS n) s`, i+1).Scan(&p.actor, &p.src, &p.dst))
	}
	assertConsistent(t, owner)
	return owner, pairs
}

// Capture SQL and bound arguments directly from repository calls.
type captureKey struct{}
type captureTracer struct{}

func (captureTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if dest, ok := ctx.Value(captureKey{}).(*pgx.TraceQueryStartData); ok && (strings.HasPrefix(strings.TrimSpace(d.SQL), "SELECT") || strings.HasPrefix(strings.TrimSpace(d.SQL), "WITH")) {
		*dest = d
	}
	return ctx
}
func (captureTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestQueryPlans(t *testing.T) {
	if testing.Short() {
		t.Skip("large SQL fixture")
	}
	owner, pairs := performanceFixture(t)
	app := applicationPool(t, owner)
	cfg := app.Config()
	cfg.ConnConfig.Tracer = captureTracer{}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	check(t, err)
	defer pool.Close()
	h := postgres.NewHistory(pool)
	var data pgx.TraceQueryStartData
	ctx := context.WithValue(t.Context(), captureKey{}, &data)
	explain := func(label string) {
		t.Helper()
		if data.SQL == "" {
			t.Fatal("no SQL captured")
		}
		rows, err := pool.Query(t.Context(), "EXPLAIN (ANALYZE, BUFFERS) "+data.SQL, data.Args...)
		check(t, err)
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		check(t, err)
		t.Logf("%s\n%s", label, strings.Join(lines, "\n"))
		data = pgx.TraceQueryStartData{}
	}
	hot, cold := pairs[0], pairs[1]
	_, err = postgres.NewAccounts(pool).Owned(ctx, cold.actor, cold.src)
	check(t, err)
	explain("balance")
	filter := domain.HistoryFilter{Limit: 20}
	_, err = h.Statement(ctx, hot.actor, hot.src, filter)
	check(t, err)
	explain("statement")
	_, err = h.Operations(ctx, cold.actor, false, filter)
	check(t, err)
	explain("operations")
	spent := func(label string) {
		tx, err := pool.Begin(ctx)
		check(t, err)
		_, err = (postgres.Ledger{}).Spent(ctx, tx, hot.src, time.Now())
		check(t, err)
		check(t, tx.Rollback(ctx))
		explain(label)
	}
	spent("daily sum")
	_, _, err = h.Usage(ctx, hot.actor, hot.src)
	check(t, err)
	explain("limits")
	_, err = owner.Exec(ctx, `CREATE INDEX candidate_daily ON operations(source_account_id,created_at) INCLUDE(amount) WHERE operation_type='transfer'`)
	check(t, err)
	spent("candidate daily sum")
}
