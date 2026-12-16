package handler

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/domain"
)

type Reconciler interface {
	Check(context.Context) (domain.Reconciliation, error)
}

func ReconciliationRoute(r chi.Router, checker Reconciler, tokens auth.Tokens) {
	r.With(Authenticate(tokens), AdminOnly).Get("/api/v1/admin/reconciliation", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.RawQuery != "" {
			fail(w, 400, "VALIDATION_ERROR", "No query parameters supported")
			return
		}
		report, err := checker.Check(r.Context())
		if err != nil {
			unavailable(w)
			return
		}
		respond(w, 200, report)
	})
}
