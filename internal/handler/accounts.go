package handler

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/service"
)

func AccountRoutes(r chi.Router, accounts *service.Accounts, tokens auth.Tokens) {
	const base = "/api/v1/accounts"
	r.Group(func(r chi.Router) {
		r.Use(Authenticate(tokens))
		r.Post(base, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RawQuery != "" {
				invalidAccountRequest(w)
				return
			}
			if r.ContentLength != 0 {
				var input *struct{}
				if !decode(w, r, &input) {
					return
				}
				if input == nil {
					invalidAccountRequest(w)
					return
				}
			}
			actor, _ := Identity(r.Context())
			a, err := accounts.Open(r.Context(), actor.Subject)
			if err != nil {
				unavailable(w)
				return
			}
			w.Header().Set("Location", "/api/v1/accounts/"+a.ID)
			respond(w, 201, a)
		})
		r.Get(base, func(w http.ResponseWriter, r *http.Request) {
			limit, offset, ok := page(r.URL.RawQuery)
			if !ok {
				invalidAccountRequest(w)
				return
			}
			actor, _ := Identity(r.Context())
			items, err := accounts.List(r.Context(), actor.Subject, limit, offset)
			if errors.Is(err, domain.ErrInvalidPage) {
				invalidAccountRequest(w)
				return
			}
			if err != nil {
				unavailable(w)
				return
			}
			respond(w, 200, map[string]any{"items": items, "limit": limit, "offset": offset})
		})
		r.Get(base+"/{id}", accountDetail(accounts, false))
		r.Get(base+"/{id}/balance", accountDetail(accounts, true))
	})
}

func invalidAccountRequest(w http.ResponseWriter) {
	fail(w, 400, "VALIDATION_ERROR", "Invalid account request")
}

func accountDetail(accounts *service.Accounts, balanceOnly bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := chi.URLParam(r, "id")
		id, err := uuid.Parse(raw)
		if err != nil || len(raw) != 36 || r.URL.RawQuery != "" {
			invalidAccountRequest(w)
			return
		}
		actor, _ := Identity(r.Context())
		a, err := accounts.Get(r.Context(), actor.Subject, id.String())
		if errors.Is(err, domain.ErrAccountMissing) {
			fail(w, 404, "ACCOUNT_NOT_FOUND", "Account not found")
			return
		}
		if err != nil {
			unavailable(w)
			return
		}
		if balanceOnly {
			respond(w, 200, map[string]any{"account_id": a.ID, "currency": a.Currency, "balance_kopecks": a.Balance})
			return
		}
		respond(w, 200, a)
	}
}

func page(raw string) (int, int, bool) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return 0, 0, false
	}
	limit, offset := 20, 0
	for key, v := range values {
		if len(v) != 1 {
			return 0, 0, false
		}
		n, err := strconv.ParseUint(v[0], 10, 31)
		if err != nil {
			return 0, 0, false
		}
		switch key {
		case "limit":
			limit = int(n)
		case "offset":
			offset = int(n)
		default:
			return 0, 0, false
		}
	}
	return limit, offset, true
}
