package domain

import "errors"

var (
	ErrForbidden          = errors.New("administrator required")
	ErrOperationMissing   = errors.New("operation not found")
	ErrReversalNotAllowed = errors.New("only transfers can be reversed")
	ErrAlreadyReversed    = errors.New("transfer already reversed")
)

// ReserveAdmin fingerprints only client-selected financial parameters.
// For reversals the immutable original determines both accounts and the amount.
func ReserveAdmin(op Operation, key string) (Reservation, error) {
	if !ValidKey(key) {
		return Reservation{}, ErrInvalidKey
	}
	if !validID(op.ID) || !validID(op.InitiatedBy) || op.Currency != RUB {
		return Reservation{}, ErrInvalidOperation
	}
	var target string
	switch op.Type {
	case TopUp:
		if op.Amount < 1 || op.Amount > MaxAmount {
			return Reservation{}, ErrInvalidAmount
		}
		target = op.DestinationAccountID
	case Reversal:
		target = op.OriginalOperationID
		if op.Amount != 0 {
			return Reservation{}, ErrReversalNotAllowed
		}
	default:
		return Reservation{}, ErrInvalidOperation
	}
	if !validID(target) {
		return Reservation{}, ErrInvalidOperation
	}
	return reservation(op, key, op.InitiatedBy, target)
}
