//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/config"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/handler"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
	"github.com/LoopLip/GoBank/internal/service"
)

func TestAccounts(t *testing.T) {
	owner := testPool(t)
	pool := applicationPool(t, owner)
	tokens := auth.NewTokens(config.JWT{Secret: rand.Text() + rand.Text(), Issuer: "test", TTL: time.Minute})
	router := handler.Router(slog.Default(), time.Second, pool.Ping)
	handler.AccountRoutes(router, service.NewAccounts(postgres.NewAccounts(pool)), tokens)
	actor := func(email string) (string, string) {
		user, err := postgres.NewUsers(pool).Insert(t.Context(), email, "fixture")
		check(t, err)
		token, err := tokens.Issue(user)
		check(t, err)
		return user.ID, token
	}
	uid, alice := actor("alice@example.org")
	other, bob := actor("bob@example.org")
	call := func(method, path, token, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/accounts"+path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, w.Code, want)
		}
		return w.Body.Bytes()
	}
	call("POST", "", "", "", 401)
	call("GET", "", "", "", 401)
	for _, body := range []string{`{"balance":1}`, `{"account_type":"system"}`, `{"currency":"USD"}`, `{"user_id":"` + other + `"}`, "null", "{} {}"} {
		call("POST", "", alice, body, 400)
	}
	var first, second domain.Account
	check(t, json.Unmarshal(call("POST", "", alice, "", 201), &first))
	check(t, json.Unmarshal(call("POST", "", alice, "{}", 201), &second))
	if first.ID == second.ID || first.UserID != uid || first.Type != "user" || first.Currency != "RUB" || first.Balance != 0 || first.CreatedAt.IsZero() || first.UpdatedAt.IsZero() {
		t.Fatal("invalid initial account")
	}
	var got domain.Account
	path := "/" + first.ID
	check(t, json.Unmarshal(call("GET", path, alice, "", 200), &got))
	if got != first {
		t.Fatal("detail mismatch")
	}
	var balance map[string]json.RawMessage
	check(t, json.Unmarshal(call("GET", path+"/balance", alice, "", 200), &balance))
	if len(balance) != 3 || string(balance["account_id"]) != `"`+first.ID+`"` || string(balance["currency"]) != `"RUB"` || string(balance["balance_kopecks"]) != "0" {
		t.Fatal("balance mismatch")
	}
	var system string
	check(t, owner.QueryRow(t.Context(), "SELECT id FROM accounts WHERE account_type='system'").Scan(&system))
	for _, suffix := range []string{"", "/balance"} {
		call("GET", path+suffix, "", "", 401)
		for _, id := range []string{first.ID, system, uuid.NewString()} {
			var problem handler.Problem
			check(t, json.Unmarshal(call("GET", "/"+id+suffix, bob, "", 404), &problem))
			if problem.Code != "ACCOUNT_NOT_FOUND" || problem.Message != "Account not found" {
				t.Fatal("resource disclosure")
			}
		}
	}
	for _, path := range []string{"/bad", "?limit=0", "?limit=101", "?offset=-1", "?limit=1&limit=2", "?user_id=" + uid} {
		call("GET", path, alice, "", 400)
	}
	list := func(token, query string) []domain.Account {
		var page struct {
			Items []domain.Account `json:"items"`
		}
		check(t, json.Unmarshal(call("GET", query, token, "", 200), &page))
		if page.Items == nil {
			t.Fatal("expected array")
		}
		return page.Items
	}
	if len(list(bob, "")) != 0 {
		t.Fatal("foreign accounts visible")
	}
	call("POST", "", bob, "", 201)
	all := list(alice, "")
	if len(all) != 2 || all[0].UserID != uid || all[1].UserID != uid {
		t.Fatal("wrong owner or count")
	}
	for i, q := range []string{"?limit=1", "?limit=1&offset=1"} {
		items := list(alice, q)
		if len(items) != 1 || items[0] != all[i] {
			t.Fatal("pagination mismatch")
		}
	}
}
