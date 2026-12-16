package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestIdempotencyKey(t *testing.T) {
	for _, key := range []string{"a", "A.b_9-0", strings.Repeat("x", 128)} {
		if !ValidKey(key) {
			t.Fatal("valid key rejected")
		}
	}
	for _, key := range []string{"", "a b", "a\n", "a,b", "ключ", strings.Repeat("x", 129)} {
		if _, err := ReserveTransfer(operation(), key); !errors.Is(err, ErrInvalidKey) {
			t.Fatal("invalid key accepted")
		}
	}
}

func TestTransferFingerprint(t *testing.T) {
	op := operation()
	fingerprint := func(o Operation, key string) [32]byte {
		t.Helper()
		r, err := ReserveTransfer(o, key)
		if err != nil {
			t.Fatal(err)
		}
		return r.Fingerprint
	}
	initial := fingerprint(op, "original")
	retry := op
	retry.CreatedAt = time.Now().Add(time.Hour)
	retry.ID = uuid.NewString()
	if initial != fingerprint(retry, "different-key") {
		t.Fatal("transport metadata affects fingerprint")
	}
	for _, change := range []func(*Operation){
		func(o *Operation) { o.Amount++ },
		func(o *Operation) { o.InitiatedBy = uuid.NewString() },
		func(o *Operation) { o.SourceAccountID = uuid.NewString() },
		func(o *Operation) { o.DestinationAccountID = uuid.NewString() },
		func(o *Operation) {
			o.SourceAccountID, o.DestinationAccountID = o.DestinationAccountID, o.SourceAccountID
		},
	} {
		modified := op
		change(&modified)
		if initial == fingerprint(modified, "original") {
			t.Fatal("changed payment produced identical fingerprint")
		}
	}
}
