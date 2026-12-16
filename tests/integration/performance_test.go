//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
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

const clients = 8

type requestSpec struct{ path, body, token string }
type sample struct {
	elapsed time.Duration
	status  int
}

// One iteration is a complete, fixed-size load profile on a fresh PostgreSQL.
func BenchmarkHTTP(b *testing.B) {
	for _, size := range []int32{4, 12} {
		b.Run(fmt.Sprintf("pool%d", size), func(b *testing.B) {
			for range b.N {
				runProfile(b, size)
			}
		})
	}
}

func runProfile(b *testing.B, size int32) {
	b.StopTimer()
	owner, pairs := performanceFixture(b)
	app := applicationPool(b, owner)
	cfg := app.Config()
	app.Close()
	cfg.MaxConns = size
	cfg.MinConns = size
	pool, err := pgxpool.NewWithConfig(b.Context(), cfg)
	check(b, err)
	defer pool.Close()
	tokens := auth.NewTokens(config.JWT{Secret: rand.Text() + rand.Text(), Issuer: "benchmark", TTL: time.Hour})
	policy := domain.TransferLimits{MinAmount: 1, MaxAmount: domain.MaxAmount, DailyLimit: 500000000}
	accounts := service.NewAccounts(postgres.NewAccounts(pool))
	transfers := service.NewTransfers(database.NewRunner(pool, 5*time.Second, 2), postgres.Ledger{}, policy)
	history := service.NewHistory(postgres.NewHistory(pool), accounts, policy)
	router := handler.Router(slog.New(slog.DiscardHandler), 10*time.Second, pool.Ping)
	handler.AccountRoutes(router, accounts, tokens)
	handler.HistoryRoutes(router, history, transfers, tokens)
	server := httptest.NewServer(router)
	defer server.Close()
	client := server.Client()
	client.Timeout = 15 * time.Second
	client.Transport.(*http.Transport).MaxIdleConnsPerHost = clients
	jwt := make(map[string]string)
	for _, p := range pairs {
		jwt[p.actor], err = tokens.Issue(domain.User{ID: p.actor, Role: domain.RoleUser})
		check(b, err)
	}
	specs := func(label string, i int) requestSpec {
		p := pairs[i+1]
		if label == "C" || label == "D" {
			p = pairs[9]
		}
		if label == "E-statement" || label == "E-limits" {
			p = pairs[0]
		}
		req := requestSpec{token: jwt[p.actor]}
		switch label {
		case "A":
			req.path = "/accounts/" + p.src + "/balance"
		case "E-statement":
			req.path = "/accounts/" + p.src + "/statement?limit=20"
		case "E-limits":
			req.path = "/accounts/" + p.src + "/limits"
		default:
			dst := p.dst
			if label == "C" {
				dst = pairs[i+1].dst
			}
			if label == "D" && i%2 != 0 {
				p.src, dst = dst, p.src
			}
			req.path = "/transfers"
			req.body = fmt.Sprintf(`{"source_account_id":"%s","destination_account_id":"%s","amount":100}`, p.src, dst)
		}
		return req
	}
	execute := func(spec requestSpec, key string) int {
		method := "GET"
		if spec.body != "" {
			method = "POST"
		}
		req, err := http.NewRequestWithContext(b.Context(), method, server.URL+"/api/v1"+spec.path, strings.NewReader(spec.body))
		if err != nil {
			return 0
		}
		req.Header.Set("Authorization", "Bearer "+spec.token)
		if method == "POST" {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", key)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil || !json.Valid(body) {
			return 0
		}
		if resp.StatusCode == 409 {
			var problem handler.Problem
			if json.Unmarshal(body, &problem) == nil && (problem.Code == "INSUFFICIENT_FUNDS" || problem.Code == "TRANSFER_LIMIT_EXCEEDED") {
				return 409
			}
			return 0
		}
		return resp.StatusCode
	}
	// Establish all database connections before the timed runs.
	func() {
		for range size {
			conn, err := pool.Acquire(b.Context())
			check(b, err)
			defer conn.Release()
		}
	}()
	for i := range clients {
		if execute(specs("A", i), "") != 200 {
			b.Fatal("balance warmup failed")
		}
	}
	operations := 52000
	for _, label := range []string{"A", "B", "C", "D", "E-statement", "E-limits"} {
		if label == "E-limits" {
			spent, _, err := postgres.NewHistory(pool).Usage(b.Context(), pairs[0].actor, pairs[0].src)
			check(b, err)
			if spent != 5000 {
				b.Fatal("unexpected daily fixture volume; rerun outside the UTC day boundary")
			}
		}
		want := 200
		if specs(label, 0).body != "" {
			want = 201
		}
		const perClient = 100
		results := make([]sample, clients*perClient)
		var ready, workers sync.WaitGroup
		ready.Add(clients)
		gate := make(chan struct{})
		for i := range clients {
			workers.Go(func() {
				spec := specs(label, i)
				ready.Done()
				<-gate
				for j := range perClient {
					n := i*perClient + j
					key := fmt.Sprintf("%s-%d", label, n)
					start := time.Now()
					status := execute(spec, key)
					results[n] = sample{time.Since(start), status}
				}
			})
		}
		ready.Wait()
		b.StartTimer()
		start := time.Now()
		close(gate)
		workers.Wait()
		duration := time.Since(start)
		b.StopTimer()
		ok, declined := 0, 0
		var total time.Duration
		for _, r := range results {
			total += r.elapsed
			switch r.status {
			case want:
				ok++
			case 409:
				declined++
			}
		}
		slices.SortFunc(results, func(x, y sample) int { return int(x.elapsed - y.elapsed) })
		ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
		percentile := func(n int) float64 { return ms(results[(len(results)*n+99)/100-1].elapsed) }
		var count int
		check(b, pool.QueryRow(b.Context(), "SELECT count(*) FROM operations").Scan(&count))
		if want == 201 {
			operations += ok
		}
		if count != operations {
			b.Fatalf("expected %d operations, got %d", operations, count)
		}
		assertConsistent(b, pool)
		b.Logf("PROFILE pool=%d case=%s n=%d clients=%d ok=%d declined=%d errors=%d seconds=%.4f rps=%.2f mean=%.3f p50=%.3f p95=%.3f p99=%.3f operations=%d consistent=true",
			size, label, len(results), clients, ok, declined, len(results)-ok-declined, duration.Seconds(), float64(ok)/duration.Seconds(), ms(total)/float64(len(results)), percentile(50), percentile(95), percentile(99), count)
		if ok != len(results) {
			b.Fatalf("unexpected status in %s", label)
		}
	}
	b.StartTimer()
}
