//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/config"
	"github.com/LoopLip/GoBank/internal/database"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/handler"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
	"github.com/LoopLip/GoBank/internal/service"
)

func TestAdminMovements(t *testing.T) {
	ctx := t.Context()
	owner := testPool(t)
	pool := applicationPool(t, owner)
	runner := database.NewRunner(pool, 5*time.Second, 0)
	ledger := postgres.Ledger{}
	admin := service.NewAdminMovements(runner, ledger)
	transfers := service.NewTransfers(runner, ledger, domain.TransferLimits{MinAmount: 1, MaxAmount: domain.MaxAmount, DailyLimit: 500000000})
	alice, err := postgres.NewUsers(pool).Insert(ctx, "alice@example.org", "fixture")
	check(t, err)
	bob, err := postgres.NewUsers(pool).Insert(ctx, "bob@example.org", "fixture")
	check(t, err)
	first, err := postgres.NewUsers(owner).InsertAdmin(ctx, "first@example.org", "fixture")
	check(t, err)
	second, err := postgres.NewUsers(owner).InsertAdmin(ctx, "second@example.org", "fixture")
	check(t, err)
	accounts := postgres.NewAccounts(pool)
	a, err := accounts.Open(ctx, alice.ID)
	check(t, err)
	b, err := accounts.Open(ctx, bob.ID)
	check(t, err)
	var system string
	check(t, pool.QueryRow(ctx, "SELECT id FROM accounts WHERE account_type='system'").Scan(&system))

	tokens := auth.NewTokens(config.JWT{Secret: rand.Text() + rand.Text(), Issuer: "test", TTL: time.Minute})
	router := handler.Router(slog.Default(), 5*time.Second, pool.Ping)
	handler.AdminMovementRoutes(router, admin, tokens)
	userToken, err := tokens.Issue(alice)
	check(t, err)
	token, err := tokens.Issue(first)
	check(t, err)
	top := func(id string) string { return "/api/v1/admin/accounts/" + id + "/top-ups" }
	reverse := func(id string) string { return "/api/v1/admin/transfers/" + id + "/reversal" }
	call := func(path, access, key, body string, status int, code string) string {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		if access != "" {
			r.Header.Set("Authorization", "Bearer "+access)
		}
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		var response handler.Problem
		check(t, json.Unmarshal(w.Body.Bytes(), &response))
		if w.Code != status || response.Code != code {
			t.Fatalf("%s expected %d %s got %d %s", path, status, code, w.Code, w.Body)
		}
		return w.Body.String()
	}
	const amount = `{"amount":1000}`
	call(top(a.ID), "", "fund", amount, 401, "UNAUTHORIZED")
	call(top(a.ID), userToken, "fund", amount, 403, "FORBIDDEN")
	call(top(a.ID), token, "", amount, 400, "VALIDATION_ERROR")
	call(top(a.ID), token, "fund", `{"amount":0}`, 400, "INVALID_AMOUNT")
	call(top(a.ID), token, "fund", `{"amount":1.5}`, 400, "VALIDATION_ERROR")
	call(top(a.ID), token, "fund", `{"amount":100000001}`, 400, "INVALID_AMOUNT")
	call(top(system), token, "fund", amount, 404, "ACCOUNT_NOT_FOUND")
	call(top(uuid.NewString()), token, "fund", amount, 404, "ACCOUNT_NOT_FOUND")
	_, err = admin.TopUp(ctx, alice.ID, a.ID, 1000, "forbidden")
	if !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("service allowed ordinary user")
	}
	funded := call(top(a.ID), token, "fund", amount, 201, "")
	if call(top(a.ID), token, "fund", `{ "amount" : 1000 }`, 200, "") != funded {
		t.Fatal("changed top-up replay")
	}
	call(top(a.ID), token, "fund", `{"amount":999}`, 409, "IDEMPOTENCY_CONFLICT")
	call(top(b.ID), token, "fund", amount, 409, "IDEMPOTENCY_CONFLICT")
	var funding struct{ ID string }
	check(t, json.Unmarshal([]byte(funded), &funding))
	call(reverse(funding.ID), token, "bad", "", 409, "REVERSAL_NOT_ALLOWED")
	call(reverse(uuid.NewString()), token, "bad", "", 404, "OPERATION_NOT_FOUND")

	assertState := func(x, y, total int64, count int) {
		t.Helper()
		const q = `
 SELECT (SELECT balance FROM accounts WHERE id=$1)=$3
 AND (SELECT balance FROM accounts WHERE id=$2)=$4
 AND (SELECT balance FROM accounts WHERE account_type='system')=-($5::bigint)
 AND (SELECT count(*) FROM operations)=$6::bigint
 AND (SELECT count(*) FROM idempotency_keys)=$6::bigint
 AND (SELECT count(*) FROM ledger_entries)=2*$6::bigint
 AND NOT EXISTS (
   SELECT 1 FROM accounts a LEFT JOIN ledger_entries e ON e.account_id=a.id
   GROUP BY a.id HAVING a.balance<>coalesce(sum(e.amount_delta),0)
 )
 AND NOT EXISTS (
   SELECT 1 FROM operations o LEFT JOIN ledger_entries e ON e.operation_id=o.id
   GROUP BY o.id HAVING count(e.id)<>2 OR sum(e.amount_delta)<>0
   OR count(*) FILTER(WHERE e.account_id=o.source_account_id AND e.amount_delta=-o.amount)<>1
   OR count(*) FILTER(WHERE e.account_id=o.destination_account_id AND e.amount_delta=o.amount)<>1
 )`
		var valid bool
		check(t, pool.QueryRow(ctx, q, a.ID, b.ID, x, y, total, count).Scan(&valid))
		if !valid {
			t.Fatalf("invalid ledger after %d operations", count)
		}
	}
	assertState(1000, 0, 1000, 1)
	original, err := transfers.Transfer(ctx, alice.ID, a.ID, b.ID, 600, "pay")
	check(t, err)
	snapshot := func() string {
		var rows string
		check(t, pool.QueryRow(ctx, `SELECT jsonb_agg(to_jsonb(o)||jsonb_build_object('entry',to_jsonb(e)) ORDER BY e.id)::text
 FROM operations o JOIN ledger_entries e ON e.operation_id=o.id WHERE o.id=$1`, original.ID).Scan(&rows))
		return rows
	}
	history := snapshot()
	_, err = transfers.Transfer(ctx, bob.ID, b.ID, a.ID, 500, "spend")
	check(t, err)
	path := reverse(original.ID)
	call(path, userToken, "fund", "", 403, "FORBIDDEN")
	call(path, token, "fund", `{"amount":1}`, 400, "VALIDATION_ERROR")
	call(path, token, "fund", "", 409, "INSUFFICIENT_FUNDS")
	assertState(900, 100, 1000, 3)
	call(top(b.ID), token, "restore", `{"amount":500}`, 201, "")
	// Reuse the same key across types and after the failed reversal.
	result := call(path, token, "fund", "{}", 201, "")
	var refund struct {
		ID          string
		Original    string `json:"original_operation_id"`
		Source      string `json:"source_account_id"`
		Destination string `json:"destination_account_id"`
		Amount      int64  `json:"amount_kopecks"`
	}
	check(t, json.Unmarshal([]byte(result), &refund))
	if refund.Original != original.ID || refund.Source != b.ID || refund.Destination != a.ID || refund.Amount != 600 {
		t.Fatal("wrong reversal")
	}
	if call(path, token, "fund", "", 200, "") != result {
		t.Fatal("changed reversal replay")
	}
	call(path, token, "again", "", 409, "REVERSAL_ALREADY_EXISTS")
	call(reverse(refund.ID), token, "bad", "", 409, "REVERSAL_NOT_ALLOWED")
	call(reverse(refund.ID), token, "fund", "", 409, "IDEMPOTENCY_CONFLICT")
	if snapshot() != history {
		t.Fatal("original history changed")
	}
	assertState(1500, 0, 1500, 5)

	payment, err := transfers.Transfer(ctx, alice.ID, a.ID, b.ID, 300, "race")
	check(t, err)
	gate := make(chan struct{})
	replies := make(chan error, 8)
	for i := range 8 {
		actor := []string{first.ID, second.ID}[i%2]
		go func() {
			<-gate
			_, err := admin.Reverse(ctx, actor, payment.ID, fmt.Sprintf("reverse-%d", i))
			replies <- err
		}()
	}
	close(gate)
	successes := 0
	for range 8 {
		err := <-replies
		if err == nil {
			successes++
		} else if !errors.Is(err, domain.ErrAlreadyReversed) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful reversals: %d", successes)
	}
	assertState(1500, 0, 1500, 7)

	start := make(chan struct{})
	for range 8 {
		go func() {
			<-start
			_, err := admin.TopUp(ctx, first.ID, b.ID, 10, "parallel-funding")
			replies <- err
		}()
	}
	close(start)
	for range 8 {
		check(t, <-replies)
	}
	assertState(1500, 10, 1510, 8)
	assertConsistent(t, pool)
}
