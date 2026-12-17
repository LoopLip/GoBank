//go:build integration

package integration

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/config"
	"github.com/LoopLip/GoBank/internal/handler"
	"github.com/LoopLip/GoBank/internal/repository/postgres"
	"github.com/LoopLip/GoBank/internal/service"
)

func applicationPool(t testing.TB, owner *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	_, err := owner.Exec(ctx, "CREATE ROLE gobank_app")
	check(t, err)
	grants, err := os.ReadFile("../../scripts/grants.sql")
	check(t, err)
	_, err = owner.Exec(ctx, string(grants))
	check(t, err)
	cfg := owner.Config()
	cfg.ConnConfig.RuntimeParams["role"] = "gobank_app"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	check(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func TestAuthentication(t *testing.T) {
	ctx := t.Context()
	owner := testPool(t)
	pool := applicationPool(t, owner)
	store := postgres.NewUsers(pool)
	_, err := store.InsertAdmin(ctx, "blocked@example.org", "test")
	state(t, err, "42501")
	tokens := auth.NewTokens(config.JWT{Secret: rand.Text() + rand.Text(), Issuer: "test", TTL: time.Minute})
	users, err := service.NewUsers(store, tokens)
	check(t, err)
	var logs bytes.Buffer
	r := handler.Router(slog.New(slog.NewJSONHandler(&logs, nil)), 10*time.Second, pool.Ping)
	handler.UserRoutes(r, users, tokens)
	r.With(handler.Authenticate(tokens), handler.AdminOnly).Get("/protected", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	password := rand.Text()
	call := func(path, body, token string, want int) map[string]string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "plain" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
		if strings.Contains(w.Body.String(), "password_hash") || strings.Contains(w.Body.String(), password) {
			t.Fatal("credentials in response")
		}
		var data map[string]string
		if want != 204 {
			check(t, json.Unmarshal(w.Body.Bytes(), &data))
		}
		return data
	}
	const register = "/api/v1/auth/register"
	const login = "/api/v1/auth/login"
	const me = "/api/v1/users/me"
	body := fmt.Sprintf(`{"email":"Test@example.org","password":%q}`, password)
	call(register, "plain", "", 415)
	call(register+"?role=admin", body, "", 400)
	call(register, body+" {}", "", 400)
	call(register, strings.TrimSuffix(body, "}")+`,"role":"admin"}`, "", 400)
	user := call(register, body, "", 201)
	if user["role"] != "user" || user["email"] != "test@example.org" || user["id"] == "" {
		t.Fatal("unexpected user")
	}
	call(register, strings.Replace(body, "Test", "test", 1), "", 409)
	_, hash, err := store.Credentials(ctx, user["email"])
	check(t, err)
	check(t, bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)))
	wrong := call(login, strings.Replace(body, password, "wrong", 1), "", 401)
	missing := call(login, strings.Replace(body, "Test", "missing", 1), "", 401)
	if wrong["code"] != "INVALID_CREDENTIALS" || wrong["code"] != missing["code"] || wrong["message"] != missing["message"] {
		t.Fatal("inconsistent errors")
	}
	call(login+"?email=other", body, "", 400)
	token := call(login, body, "", 200)["access_token"]
	call(me+"?user_id=other", "", token, 400)
	call(me, "", "", 401)
	call(me, "", "invalid", 401)
	if call(me, "", token, 200)["id"] != user["id"] {
		t.Fatal("wrong identity")
	}
	call("/protected", "", token, 403)
	cmd := exec.CommandContext(ctx, "go", "run", "../../cmd/admin", "admin@example.org")
	cmd.Env = append(os.Environ(), "DATABASE_URL="+owner.Config().ConnString())
	cmd.Stdin = strings.NewReader(password + "\n")
	if err := cmd.Run(); err != nil {
		t.Fatalf("admin CLI: %v", err)
	}
	admin := call(login, strings.Replace(body, "Test", "admin", 1), "", 200)["access_token"]
	if call(me, "", admin, 200)["role"] != "admin" {
		t.Fatal("expected admin")
	}
	call("/protected", "", admin, 204)
	for _, s := range []string{token, admin, password, hash, user["email"]} {
		if strings.Contains(logs.String(), s) {
			t.Fatal("sensitive log data")
		}
	}
}
