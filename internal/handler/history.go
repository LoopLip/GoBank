package handler

import (
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/service"
)

func HistoryRoutes(r chi.Router, h *service.History, transfers *service.Transfers, tokens auth.Tokens) {
	user := r.With(Authenticate(tokens))
	user.Post("/api/v1/transfers", createTransfer(transfers))
	user.Get("/api/v1/accounts/{id}/limits", accountHistory(h, false))
	user.Get("/api/v1/accounts/{id}/statement", accountHistory(h, true))
	admin := r.With(Authenticate(tokens), AdminOnly)
	admin.Get("/api/v1/admin/users", directory(h, true))
	admin.Get("/api/v1/admin/accounts", directory(h, false))
	for _, path := range []string{"/api/v1/operations", "/api/v1/transfers", "/api/v1/admin/operations"} {
		all := path == "/api/v1/admin/operations"
		target := user
		if all {
			target = admin
		}
		list := operations(h, all, path == "/api/v1/transfers")
		target.Get(path, list)
		target.Get(path+"/{id}", list)
	}
}

func currentUser(r *http.Request) domain.User {
	claims, _ := Identity(r.Context())
	return domain.User{ID: claims.Subject, Role: claims.Role}
}

func createTransfer(s *service.Transfers) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, err := idempotencyKey(r)
		if writeKeyError(w, err) {
			return
		}
		if r.URL.RawQuery != "" {
			invalidAccountRequest(w)
			return
		}
		var input struct {
			Source      string `json:"source_account_id"`
			Destination string `json:"destination_account_id"`
			Amount      int64  `json:"amount"`
		}
		if !decode(w, r, &input) {
			return
		}
		src, e1 := uuid.Parse(input.Source)
		dst, e2 := uuid.Parse(input.Destination)
		if e1 != nil || e2 != nil || len(input.Source) != 36 || len(input.Destination) != 36 {
			invalidAccountRequest(w)
			return
		}
		result, err := s.Transfer(r.Context(), currentUser(r).ID, src.String(), dst.String(), input.Amount, key)
		result.InitiatedBy = ""
		writeMovement(w, result, err)
	}
}

func filter(raw string, history bool) (domain.HistoryFilter, bool) {
	var f domain.HistoryFilter
	q, err := url.ParseQuery(raw)
	if err != nil {
		return f, false
	}
	if history {
		for _, key := range []string{"from", "to", "type"} {
			if q.Has(key) && (len(q[key]) != 1 || q.Get(key) == "") {
				return f, false
			}
		}
		f.Type = q.Get("type")
		switch f.Type {
		case "", domain.Transfer, domain.TopUp, domain.Reversal:
		default:
			return f, false
		}
		q.Del("type")
		for _, key := range []string{"from", "to"} {
			if !q.Has(key) {
				continue
			}
			at, err := time.Parse(time.RFC3339Nano, q.Get(key))
			if err != nil || at.Nanosecond()%1000 != 0 {
				return f, false
			}
			if key == "from" {
				f.From = &at
			} else {
				f.To = &at
			}
			q.Del(key)
		}
		if f.From != nil && f.To != nil && !f.From.Before(*f.To) {
			return f, false
		}
	}
	var ok bool
	f.Limit, f.Offset, ok = page(q.Encode())
	return f, ok && f.Limit >= 1 && f.Limit <= 100
}

func writeHistory(w http.ResponseWriter, f domain.HistoryFilter, items any, err error) {
	if err != nil {
		writeMovement(w, service.MovementResult{}, err)
		return
	}
	respond(w, 200, map[string]any{"items": items, "limit": f.Limit, "offset": f.Offset})
}

func accountHistory(h *service.History, statement bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := chi.URLParam(r, "id")
		id, err := uuid.Parse(raw)
		if err != nil || len(raw) != 36 {
			invalidAccountRequest(w)
			return
		}
		actor := currentUser(r).ID
		if !statement {
			if r.URL.RawQuery != "" {
				invalidAccountRequest(w)
				return
			}
			usage, err := h.Limits(r.Context(), actor, id.String())
			if err != nil {
				writeMovement(w, service.MovementResult{}, err)
				return
			}
			respond(w, 200, usage)
			return
		}
		f, ok := filter(r.URL.RawQuery, true)
		if !ok {
			invalidAccountRequest(w)
			return
		}
		entries, err := h.Statement(r.Context(), actor, id.String(), f)
		writeHistory(w, f, entries, err)
	}
}

func operations(h *service.History, all, transfers bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, ok := filter(r.URL.RawQuery, true)
		if !ok {
			invalidAccountRequest(w)
			return
		}
		if transfers {
			if f.Type != "" && f.Type != domain.Transfer {
				invalidAccountRequest(w)
				return
			}
			f.Type = domain.Transfer
		}
		if raw := chi.URLParam(r, "id"); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil || len(raw) != 36 || r.URL.RawQuery != "" {
				invalidAccountRequest(w)
				return
			}
			f.ID = id.String()
			f.Limit = 1
		}
		items, err := h.Operations(r.Context(), currentUser(r), all, f)
		if err != nil {
			writeMovement(w, service.MovementResult{}, err)
			return
		}
		if f.ID != "" {
			respond(w, 200, operationBody(items[0]))
			return
		}
		out := make([]map[string]any, 0, len(items))
		for _, item := range items {
			out = append(out, operationBody(item))
		}
		writeHistory(w, f, out, nil)
	}
}

func directory(h *service.History, users bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, ok := filter(r.URL.RawQuery, false)
		if !ok {
			invalidAccountRequest(w)
			return
		}
		if users {
			items, err := h.Users(r.Context(), currentUser(r), f)
			writeHistory(w, f, items, err)
			return
		}
		items, err := h.Accounts(r.Context(), currentUser(r), f)
		writeHistory(w, f, items, err)
	}
}
