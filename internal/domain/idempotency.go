package domain

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"regexp"

	"github.com/google/uuid"
)

var (
	ErrInvalidKey          = errors.New("invalid idempotency key")
	ErrIdempotencyConflict = errors.New("idempotency key already used with different parameters")
	keyPattern             = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
)

func ValidKey(key string) bool { return keyPattern.MatchString(key) }

type Reservation struct {
	ActorID     string
	Type        string
	Key         string
	Fingerprint [sha256.Size]byte
	OperationID string
}

// ReserveTransfer builds a versioned fingerprint independent of JSON encoding,
// the allocated operation ID, and the time of the request.
func ReserveTransfer(op Operation, key string) (Reservation, error) {
	if !ValidKey(key) {
		return Reservation{}, ErrInvalidKey
	}
	if op.Type != Transfer || op.Currency != RUB || !validID(op.ID) || op.OriginalOperationID != "" {
		return Reservation{}, ErrInvalidOperation
	}
	if err := ValidateMovement(op.InitiatedBy, op.SourceAccountID, op.DestinationAccountID, op.Amount); err != nil {
		return Reservation{}, err
	}
	return reservation(op, key, op.InitiatedBy, op.SourceAccountID, op.DestinationAccountID)
}

func reservation(op Operation, key string, ids ...string) (Reservation, error) {
	data := []byte("v1\x00" + op.Type + "\x00RUB\x00")
	for _, s := range ids {
		id, err := uuid.Parse(s)
		if err != nil {
			return Reservation{}, ErrInvalidOperation
		}
		data = append(data, id[:]...)
	}
	if op.Type != Reversal {
		data = binary.BigEndian.AppendUint64(data, uint64(op.Amount))
	}
	return Reservation{ActorID: op.InitiatedBy, Type: op.Type, Key: key, Fingerprint: sha256.Sum256(data), OperationID: op.ID}, nil
}
