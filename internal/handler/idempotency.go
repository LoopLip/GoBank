package handler

import (
	"errors"
	"net/http"

	"github.com/LoopLip/GoBank/internal/domain"
)

func idempotencyKey(r *http.Request) (string, error) {
	values := r.Header.Values("Idempotency-Key")
	if len(values) != 1 || !domain.ValidKey(values[0]) {
		return "", domain.ErrInvalidKey
	}
	return values[0], nil
}

// writeKeyError reports whether the error was handled.
func writeKeyError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, domain.ErrInvalidKey):
		fail(w, http.StatusBadRequest, "VALIDATION_ERROR", "Expected one valid Idempotency-Key")
	case errors.Is(err, domain.ErrIdempotencyConflict):
		fail(w, http.StatusConflict, "IDEMPOTENCY_CONFLICT", "Key already used with different parameters")
	default:
		return false
	}
	return true
}
