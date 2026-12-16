package handler

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/LoopLip/GoBank/internal/domain"
)

func TestIdempotencyHeader(t *testing.T) {
	for _, values := range [][]string{nil, {""}, {"bad key"}, {"one", "two"}, {"one", "one"}, {"one,two"}, {"Key-1"}} {
		r := httptest.NewRequest("POST", "/", nil)
		for _, value := range values {
			r.Header.Add("Idempotency-Key", value)
		}
		key, err := idempotencyKey(r)
		if len(values) == 1 && values[0] == "Key-1" {
			if err != nil || key != "Key-1" {
				t.Fatal("invalid key extraction")
			}
			continue
		}
		w := httptest.NewRecorder()
		if !writeKeyError(w, err) || w.Code != 400 {
			t.Fatal("invalid header accepted")
		}
	}
}

func TestKeyConflict(t *testing.T) {
	w := httptest.NewRecorder()
	w.Header().Set("X-Request-ID", "request")
	if !writeKeyError(w, fmt.Errorf("transfer: %w", domain.ErrIdempotencyConflict)) || w.Code != 409 {
		t.Fatal("expected conflict")
	}
	var p Problem
	if json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Code != "IDEMPOTENCY_CONFLICT" || p.RequestID != "request" {
		t.Fatal(p)
	}
}
