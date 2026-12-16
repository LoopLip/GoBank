package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/service"
)

func AdminMovementRoutes(r chi.Router, admin *service.AdminMovements, tokens auth.Tokens) {
	protected := r.With(Authenticate(tokens), AdminOnly)
	protected.Post("/api/v1/admin/accounts/{id}/top-ups", func(w http.ResponseWriter, r *http.Request) {
		actor, target, key, ok := adminRequest(w, r)
		if !ok {
			return
		}
		var body struct {
			Amount int64 `json:"amount"`
		}
		if !decode(w, r, &body) {
			return
		}
		result, err := admin.TopUp(r.Context(), actor, target, body.Amount, key)
		writeMovement(w, result, err)
	})
	protected.Post("/api/v1/admin/transfers/{id}/reversal", func(w http.ResponseWriter, r *http.Request) {
		actor, target, key, ok := adminRequest(w, r)
		if !ok {
			return
		}
		if r.ContentLength != 0 {
			var empty *struct{}
			if !decode(w, r, &empty) {
				return
			}
			if empty == nil {
				fail(w, 400, "VALIDATION_ERROR", "Expected an empty object")
				return
			}
		}
		result, err := admin.Reverse(r.Context(), actor, target, key)
		writeMovement(w, result, err)
	})
}

func adminRequest(w http.ResponseWriter, r *http.Request) (actor, target, key string, ok bool) {
	claims, authenticated := Identity(r.Context())
	if !authenticated {
		unauthorized(w)
		return
	}
	raw := chi.URLParam(r, "id")
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 || id == uuid.Nil || r.URL.RawQuery != "" {
		fail(w, 400, "VALIDATION_ERROR", "Invalid operation request")
		return
	}
	key, err = idempotencyKey(r)
	if writeKeyError(w, err) {
		return
	}
	return claims.Subject, id.String(), key, true
}

func writeMovement(w http.ResponseWriter, result service.MovementResult, err error) {
	if err != nil {
		if writeKeyError(w, err) {
			return
		}
		switch {
		case errors.Is(err, domain.ErrDailyLimit):
			fail(w, 409, "TRANSFER_LIMIT_EXCEEDED", "Daily transfer limit exceeded")
		case errors.Is(err, domain.ErrSameAccount):
			fail(w, 400, "SAME_ACCOUNT_TRANSFER", "Accounts must differ")
		case errors.Is(err, domain.ErrInvalidOperation):
			fail(w, 400, "VALIDATION_ERROR", "Invalid operation")
		case errors.Is(err, domain.ErrForbidden):
			fail(w, 403, "FORBIDDEN", "Administrator role required")
		case errors.Is(err, domain.ErrInvalidAmount):
			fail(w, 400, "INVALID_AMOUNT", "Invalid amount in kopecks")
		case errors.Is(err, domain.ErrAccountMissing):
			fail(w, 404, "ACCOUNT_NOT_FOUND", "Account not found")
		case errors.Is(err, domain.ErrOperationMissing):
			fail(w, 404, "OPERATION_NOT_FOUND", "Operation not found")
		case errors.Is(err, domain.ErrAlreadyReversed):
			fail(w, 409, "REVERSAL_ALREADY_EXISTS", "Transfer already reversed")
		case errors.Is(err, domain.ErrReversalNotAllowed):
			fail(w, 409, "REVERSAL_NOT_ALLOWED", "Only transfers can be reversed")
		case errors.Is(err, domain.ErrInsufficientFunds):
			fail(w, 409, "INSUFFICIENT_FUNDS", "Insufficient funds")
		case errors.Is(err, domain.ErrBalanceLimit):
			fail(w, 409, "BALANCE_LIMIT_EXCEEDED", "Balance limit exceeded")
		default:
			unavailable(w)
		}
		return
	}
	status := http.StatusCreated
	if out, ok := w.(*trackedResponse); ok {
		out.operationID = result.ID
	}
	if result.Replayed {
		status = http.StatusOK
	}
	respond(w, status, operationBody(result.Operation))
}

func operationBody(result domain.Operation) map[string]any {
	body := map[string]any{
		"id": result.ID, "operation_type": result.Type, "source_account_id": result.SourceAccountID,
		"destination_account_id": result.DestinationAccountID, "amount_kopecks": result.Amount,
		"currency": result.Currency, "created_at": result.CreatedAt.UTC(),
	}
	if result.OriginalOperationID != "" {
		body["original_operation_id"] = result.OriginalOperationID
	}
	if result.SourceAccountID == "" {
		delete(body, "source_account_id")
	}
	if result.InitiatedBy != "" {
		body["initiated_by"] = result.InitiatedBy
	}
	return body
}
