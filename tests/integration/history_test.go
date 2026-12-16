//go:build integration

package integration

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/config"
	"github.com/LoopLip/GoBank/internal/database"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/handler"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
	"github.com/LoopLip/GoBank/internal/service"
)

// Override only the post-lock timestamp for deterministic UTC boundary tests.
type datedLedger struct {
	postgres.Ledger
	at time.Time
}

func (d datedLedger) LockPair(ctx context.Context, tx pgx.Tx, a, b string) (domain.Account, domain.Account, time.Time, error) {
	src, dst, _, err := d.Ledger.LockPair(ctx, tx, a, b)
	return src, dst, d.at, err
}

func TestHistoryAndLimits(t *testing.T) {
	ctx := t.Context()
	owner := testPool(t)
	pool := applicationPool(t, owner)
	runner := database.NewRunner(pool, 10*time.Second, 0)
	ledger := postgres.Ledger{}
	policy := domain.TransferLimits{MinAmount: 1, MaxAmount: 100, DailyLimit: 100}
	admin := service.NewAdminMovements(runner, ledger)
	transfers := service.NewTransfers(runner, ledger, policy)
	store := postgres.NewAccounts(pool)
	accounts := service.NewAccounts(store)
	history := service.NewHistory(postgres.NewHistory(pool), accounts, policy)
	tokens := auth.NewTokens(config.JWT{Secret: rand.Text() + rand.Text(), Issuer: "test", TTL: time.Minute})
	router := handler.Router(slog.New(slog.DiscardHandler), 5*time.Second, pool.Ping)
	handler.AccountRoutes(router, accounts, tokens)
	handler.HistoryRoutes(router, history, transfers, tokens)
	newUser := func(name string) (domain.User, string) {
		u, err := postgres.NewUsers(pool).Insert(ctx, name+"@example.org", "fixture")
		check(t, err)
		token, err := tokens.Issue(u)
		check(t, err)
		return u, token
	}
	alice, ta := newUser("alice")
	bob, tb := newUser("bob")
	_, outsider := newUser("outsider")
	root, err := postgres.NewUsers(owner).InsertAdmin(ctx, "admin@example.org", "fixture")
	check(t, err)
	rt, err := tokens.Issue(root)
	check(t, err)
	a, err := store.Open(ctx, alice.ID)
	check(t, err)
	b, err := store.Open(ctx, bob.ID)
	check(t, err)
	c, err := store.Open(ctx, alice.ID)
	check(t, err)
	funding, err := admin.TopUp(ctx, root.ID, a.ID, 1000, "fund")
	check(t, err)

	call := func(token, path, key, body string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d %s", method, path, w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	get := func(token, path string) string { return call(token, path, "", "", 200) }
	list := func(token, path string, n int) []json.RawMessage {
		t.Helper()
		var page struct{ Items []json.RawMessage }
		check(t, json.Unmarshal([]byte(get(token, path)), &page))
		if page.Items == nil || len(page.Items) != n {
			t.Fatalf("%s: expected %d items got %d", path, n, len(page.Items))
		}
		return page.Items
	}
	base := "/accounts/" + a.ID
	limits := func(token, id string, spent int64) {
		t.Helper()
		var u domain.Usage
		check(t, json.Unmarshal([]byte(get(token, "/accounts/"+id+"/limits")), &u))
		if u.Spent != spent || u.Remaining != 100-spent || u.TransferLimits != policy || u.ResetsAt.IsZero() || u.ResetsAt.Hour() != 0 {
			t.Fatalf("usage %+v", u)
		}
	}
	limits(ta, a.ID, 0)
	get(ta, base+"/balance")
	body := func(to string, n int) string {
		return fmt.Sprintf(`{"source_account_id":"%s","destination_account_id":"%s","amount":%d}`, a.ID, to, n)
	}
	call(ta, "/transfers", "", body(b.ID, 60), 400)
	call(tb, "/transfers", "foreign", body(b.ID, 60), 404)
	call(ta, "/transfers", "same", body(a.ID, 60), 400)
	first := call(ta, "/transfers", "send", body(b.ID, 60), 201)
	var op struct {
		ID string
		At time.Time `json:"created_at"`
	}
	check(t, json.Unmarshal([]byte(first), &op))
	if op.ID == "" || op.At.IsZero() {
		t.Fatal("missing operation")
	}
	limits(ta, a.ID, 60)
	limits(tb, b.ID, 0)
	if first != get(tb, "/operations/"+op.ID) || first != get(ta, "/transfers/"+op.ID) {
		t.Fatal("participant detail mismatch")
	}
	for _, path := range []string{base + "/limits", base + "/statement", "/operations/" + op.ID, "/transfers/" + op.ID} {
		call(outsider, path, "", "", 404)
	}
	for _, path := range []string{"/admin/users", "/admin/accounts", "/admin/operations", "/admin/operations/" + op.ID} {
		call(ta, path, "", "", 403)
	}
	list(outsider, "/operations", 0)
	list(ta, "/operations", 2)
	list(tb, "/operations", 1)
	list(ta, "/transfers", 1)
	call(ta, "/transfers/"+funding.ID, "", "", 404)
	visible := get(ta, "/operations/"+funding.ID)
	for _, secret := range []string{funding.SourceAccountID, root.ID, "initiated_by", "source_account_id"} {
		if strings.Contains(visible, secret) {
			t.Fatal("internal field disclosed")
		}
	}
	if !strings.Contains(get(rt, "/admin/operations/"+funding.ID), root.ID) {
		t.Fatal("admin detail missing")
	}
	if strings.Contains(get(rt, "/admin/users"), "password") {
		t.Fatal("hash disclosed")
	}
	list(rt, "/admin/users", 4)
	list(rt, "/admin/accounts", 4)
	list(rt, "/admin/operations", 2)
	boundary := op.At.UTC().Format(time.RFC3339Nano)
	list(ta, base+"/statement?type=transfer&to="+boundary, 0)
	rows := list(ta, base+"/statement?type=transfer&from="+boundary, 1)
	var entry domain.StatementEntry
	check(t, json.Unmarshal(rows[0], &entry))
	if entry.AccountID != a.ID || entry.Delta != -60 || entry.OperationID != op.ID || entry.Currency != "RUB" {
		t.Fatal(entry)
	}
	for _, query := range []string{"?limit=101", "?offset=-1", "?from=bad", "?type=other", "?type=transfer&type=transfer", "?from=" + boundary + "&to=" + boundary, "?actor=x"} {
		call(ta, "/operations"+query, "", "", 400)
	}
	_, err = admin.Reverse(ctx, root.ID, op.ID, "return")
	check(t, err)
	limits(ta, a.ID, 60)
	limits(tb, b.ID, 0)
	call(ta, "/transfers", "exceed", body(c.ID, 41), 409)
	if call(ta, "/transfers", "send", body(b.ID, 60), 200) != first {
		t.Fatal("replay changed")
	}
	limits(ta, a.ID, 60)

	// Eight different keys compete for exactly one remaining allocation.
	gate := make(chan struct{})
	replies := make(chan error, 8)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			<-gate
			_, err := transfers.Transfer(ctx, alice.ID, a.ID, c.ID, 40, fmt.Sprintf("limit-%d", i))
			replies <- err
		})
	}
	close(gate)
	wg.Wait()
	close(replies)
	successes := 0
	for err := range replies {
		if err == nil {
			successes++
		} else if !errors.Is(err, domain.ErrDailyLimit) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("successes %d", successes)
	}
	limits(ta, a.ID, 100)
	limits(ta, c.ID, 0)
	if !strings.Contains(call(ta, "/transfers", "over", body(c.ID, 1), 409), "TRANSFER_LIMIT_EXCEEDED") {
		t.Fatal("wrong error")
	}
	if call(ta, "/transfers", "send", body(b.ID, 60), 200) != first {
		t.Fatal("replay at limit")
	}
	list(ta, "/operations", 4)
	list(ta, "/transfers", 2)
	list(ta, "/operations?type=reversal", 1)
	if string(list(ta, "/operations?limit=1", 1)[0]) == string(list(ta, "/operations?limit=1&offset=1", 1)[0]) {
		t.Fatal("duplicate page")
	}
	var consistent bool
	check(t, pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations)=4
 AND (SELECT count(*) FROM idempotency_keys)=4 AND (SELECT count(*) FROM ledger_entries)=8
 AND (SELECT balance FROM accounts WHERE id=$1)=960
 AND (SELECT balance FROM accounts WHERE id=$2)=40
 AND (SELECT sum(balance) FROM accounts)=0`, a.ID, c.ID).Scan(&consistent))
	if !consistent {
		t.Fatal("database state after concurrent limit checks")
	}

	midnight := time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)
	dated := func(at time.Time) *service.Transfers {
		return service.NewTransfers(runner, datedLedger{ledger, at}, policy)
	}
	before := dated(midnight.Add(-time.Microsecond))
	_, err = before.Transfer(ctx, alice.ID, a.ID, b.ID, 100, "before")
	check(t, err)
	_, err = before.Transfer(ctx, alice.ID, a.ID, b.ID, 1, "too-early")
	if !errors.Is(err, domain.ErrDailyLimit) {
		t.Fatal(err)
	}
	_, err = dated(midnight).Transfer(ctx, alice.ID, a.ID, b.ID, 100, "after")
	check(t, err)
	list(ta, "/operations?from=2035-01-01T00:00:00Z", 1)
}
