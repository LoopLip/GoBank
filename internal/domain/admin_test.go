package domain

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestAdminReservation(t *testing.T) {
	op := Operation{ID: uuid.NewString(), Type: TopUp, InitiatedBy: uuid.NewString(), DestinationAccountID: uuid.NewString(), Amount: MaxAmount, Currency: RUB}
	first, err := ReserveAdmin(op, "key")
	if err != nil {
		t.Fatal(err)
	}
	op.ID = uuid.NewString()
	retry, err := ReserveAdmin(op, "key")
	if err != nil || first.Fingerprint != retry.Fingerprint {
		t.Fatal("unstable fingerprint")
	}
	op.Amount--
	changed, err := ReserveAdmin(op, "key")
	if err != nil || first.Fingerprint == changed.Fingerprint {
		t.Fatal("amount missing from fingerprint")
	}
	op.Type = Reversal
	op.OriginalOperationID = op.DestinationAccountID
	op.DestinationAccountID = ""
	if _, err := ReserveAdmin(op, "key"); !errors.Is(err, ErrReversalNotAllowed) {
		t.Fatal("accepted explicit reversal amount")
	}
	op.Amount = 0
	reversal, err := ReserveAdmin(op, "key")
	if err != nil || reversal.Fingerprint == first.Fingerprint {
		t.Fatal("invalid reversal fingerprint")
	}
	op.OriginalOperationID = uuid.NewString()
	other, err := ReserveAdmin(op, "key")
	if err != nil || other.Fingerprint == reversal.Fingerprint {
		t.Fatal("original missing from fingerprint")
	}
}
