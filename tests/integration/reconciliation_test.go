//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/config"
	"github.com/LoopLip/GoBank/internal/database"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/handler"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
	"github.com/LoopLip/GoBank/internal/service"
)

func assertConsistent(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	report, err := postgres.NewReconciler(pool).Check(t.Context())
	check(t, err)
	if !report.Consistent || report.Total != 0 || len(report.Violations) != 0 {
		t.Fatalf("inconsistent ledger: %+v", report)
	}
}

func TestReconciliation(t *testing.T) {
	ctx := t.Context()
	owner := testPool(t)
	pool := applicationPool(t, owner)
	assertConsistent(t, pool)
	runner := database.NewRunner(pool, 5*time.Second, 0)
	ledger := postgres.Ledger{}
	admin := service.NewAdminMovements(runner, ledger)
	transfers := service.NewTransfers(runner, ledger, domain.TransferLimits{MinAmount: 1, MaxAmount: 1000, DailyLimit: 1000})
	user, err := postgres.NewUsers(pool).Insert(ctx, "user@example.org", "fixture")
	check(t, err)
	root, err := postgres.NewUsers(owner).InsertAdmin(ctx, "admin@example.org", "fixture")
	check(t, err)
	store := postgres.NewAccounts(pool)
	a, err := store.Open(ctx, user.ID)
	check(t, err)
	b, err := store.Open(ctx, user.ID)
	check(t, err)
	funding, err := admin.TopUp(ctx, root.ID, a.ID, 1000, "fund")
	check(t, err)
	payment, err := transfers.Transfer(ctx, user.ID, a.ID, b.ID, 100, "pay")
	check(t, err)
	refund, err := admin.Reverse(ctx, root.ID, payment.ID, "refund")
	check(t, err)
	assertConsistent(t, pool)

	tokens := auth.NewTokens(config.JWT{Secret: rand.Text() + rand.Text(), Issuer: "test", TTL: time.Minute})
	router := handler.Router(slog.New(slog.DiscardHandler), 5*time.Second, pool.Ping)
	checker := postgres.NewReconciler(pool)
	handler.ReconciliationRoute(router, checker, tokens)
	call := func(actor domain.User, status int) domain.Reconciliation {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/admin/reconciliation", nil)
		if actor.ID != "" {
			token, err := tokens.Issue(actor)
			check(t, err)
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body)
		}
		var report domain.Reconciliation
		check(t, json.Unmarshal(w.Body.Bytes(), &report))
		return report
	}
	call(domain.User{}, 401)
	call(user, 403)
	if !call(root, 200).Consistent {
		t.Fatal("expected clean HTTP report")
	}

	exe := filepath.Join(t.TempDir(), "reconcile.exe")
	build := exec.CommandContext(ctx, "go", "build", "-o", exe, "../../cmd/reconcile")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	cli := func(want int) domain.Reconciliation {
		t.Helper()
		cmd := exec.CommandContext(ctx, exe)
		cmd.Env = append(os.Environ(), "DATABASE_URL="+owner.Config().ConnString())
		out, err := cmd.Output()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		if cmd.ProcessState.ExitCode() != want {
			t.Fatalf("CLI exit %d, want %d", cmd.ProcessState.ExitCode(), want)
		}
		var report domain.Reconciliation
		check(t, json.Unmarshal(out, &report))
		return report
	}
	if !cli(0).Consistent {
		t.Fatal("expected clean CLI report")
	}
	missing := exec.CommandContext(ctx, exe)
	missing.Env = append(os.Environ(), "DATABASE_URL=")
	var exit *exec.ExitError
	if err := missing.Run(); !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("missing configuration: %v", err)
	}

	// Only the disposable container owner bypasses schema guards for these fixtures.
	damage := func(sql string, args ...any) {
		t.Helper()
		_, err := owner.Exec(ctx, sql, args...)
		check(t, err)
	}
	damage("ALTER TABLE accounts DROP CONSTRAINT accounts_check, DROP CONSTRAINT accounts_currency_check")
	damage("UPDATE accounts SET balance=-1,currency='USD' WHERE id=$1", b.ID)
	damage("DELETE FROM ledger_entries WHERE operation_id=$1", funding.ID)
	damage("UPDATE ledger_entries SET amount_delta=99 WHERE operation_id=$1 AND account_id=$2", payment.ID, b.ID)
	damage("UPDATE ledger_entries SET account_id=$1 WHERE operation_id=$2 AND account_id=$3", funding.SourceAccountID, refund.ID, a.ID)
	damage("UPDATE operations SET amount=101 WHERE id=$1", refund.ID)
	damage("DELETE FROM idempotency_keys WHERE operation_id=$1", funding.ID)
	damage("UPDATE idempotency_keys SET actor_id=$1 WHERE operation_id=$2", root.ID, payment.ID)
	damage("UPDATE idempotency_keys SET request_fingerprint=decode(repeat('00',32),'hex') WHERE operation_id=$1", refund.ID)
	damage("ALTER TABLE operations DROP CONSTRAINT operations_original_operation_id_key")
	damage(`INSERT INTO operations(operation_type,source_account_id,destination_account_id,amount,initiated_by,original_operation_id)
 SELECT operation_type,source_account_id,destination_account_id,amount,initiated_by,original_operation_id FROM operations WHERE id=$1`, refund.ID)
	report := call(root, 200)
	if report.Consistent || report.Total != int64(len(report.Violations)) {
		t.Fatalf("bad report %+v", report)
	}
	want := map[string]string{
		"ACCOUNT_CURRENCY": b.ID, "BALANCE_RANGE": b.ID, "ACCOUNT_BALANCE": a.ID,
		"TOTAL_BALANCE": "all_accounts", "ENTRY_COUNT": funding.ID, "ENTRY_SUM": payment.ID,
		"ENTRY_AMOUNT": payment.ID, "ENTRY_ACCOUNTS": refund.ID, "REVERSAL": refund.ID,
		"DUPLICATE_REVERSAL": payment.ID, "KEY_COUNT": funding.ID, "KEY_LINK": "", "KEY_FINGERPRINT": "",
	}
	for _, v := range report.Violations {
		if id, ok := want[v.Invariant]; ok && v.ObjectID != "" && (id == "" || id == v.ObjectID) {
			delete(want, v.Invariant)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missed %v in %+v", want, report)
	}
	if again := cli(1); again.Total != report.Total || again.Consistent {
		t.Fatal("CLI and HTTP disagree")
	}
	// Force the global sum above MaxInt64 and exercise the report size cap.
	damage("INSERT INTO accounts(user_id,balance) SELECT $1,9223372036854775807 FROM generate_series(1,110)", user.ID)
	limited, err := checker.Check(ctx)
	check(t, err)
	if limited.Total <= 100 || len(limited.Violations) != 100 {
		t.Fatal("expected bounded details and full count")
	}
	damage("ALTER TABLE ledger_entries RENAME TO inaccessible_entries")
	call(root, 503)
}
