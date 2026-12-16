package handler

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/observability"
	"github.com/LoopLip/GoBank/internal/service"
)

func TestMetrics(t *testing.T) {
	m := observability.New()
	r := MonitoredRouter(slog.New(slog.DiscardHandler), time.Second, nil, m)
	r.Post("/api/v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Idempotency-Key") {
		case "retry":
			writeMovement(w, service.MovementResult{Replayed: true}, nil)
		case "conflict":
			writeMovement(w, service.MovementResult{}, domain.ErrIdempotencyConflict)
		case "funds":
			writeMovement(w, service.MovementResult{}, domain.ErrInsufficientFunds)
		default:
			writeMovement(w, service.MovementResult{Operation: domain.Operation{ID: "private-operation"}}, nil)
		}
	})
	for _, key := range []string{"create", "retry", "conflict", "funds"} {
		req := httptest.NewRequest("POST", "/api/v1/transfers", nil)
		req.Header.Set("Idempotency-Key", key)
		r.ServeHTTP(httptest.NewRecorder(), req)
	}
	m.Transaction(time.Millisecond, true, true)
	out := httptest.NewRecorder()
	r.ServeHTTP(out, httptest.NewRequest("GET", "/metrics", nil))
	body := out.Body.String()
	for _, line := range []string{
		`gobank_operations_total{operation_type="transfer",outcome="created"} 1`,
		`gobank_operations_total{operation_type="transfer",outcome="replay"} 1`,
		`gobank_operations_total{operation_type="transfer",outcome="failed"} 2`,
		`gobank_http_errors_total{code="IDEMPOTENCY_CONFLICT"} 1`,
		`gobank_http_errors_total{code="INSUFFICIENT_FUNDS"} 1`,
		"gobank_transaction_retries_total 1", "gobank_postgres_errors_total 1",
	} {
		if !strings.Contains(body, line+"\n") {
			t.Errorf("missing metric %s", line)
		}
	}
	if strings.Contains(body, "private-operation") {
		t.Fatal("operation ID in metrics")
	}
}
