package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// All amounts and balances are in RUB kopecks.
const (
	RUB                    = "RUB"
	MaxAmount        int64 = 100_000_000
	MaxUserBalance   int64 = 1_000_000_000_000
	MaxSystemBalance int64 = 1_000_000_000_000_000

	Transfer = "transfer"
	TopUp    = "top_up"
	Reversal = "reversal"
)

var (
	ErrInvalidAmount     = errors.New("invalid amount")
	ErrInvalidOperation  = errors.New("invalid operation")
	ErrSameAccount       = errors.New("source and destination must differ")
	ErrInsufficientFunds = errors.New("insufficient funds")
	ErrBalanceLimit      = errors.New("balance limit exceeded")
)

type Operation struct {
	ID                   string
	Type                 string
	SourceAccountID      string
	DestinationAccountID string
	Amount               int64
	Currency             string
	InitiatedBy          string
	OriginalOperationID  string
	CreatedAt            time.Time
}

type Entry struct {
	ID          string
	OperationID string
	AccountID   string
	AmountDelta int64
	CreatedAt   time.Time
}

func validID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

func ValidateMovement(actor, source, destination string, amount int64) error {
	if amount < 1 || amount > MaxAmount {
		return ErrInvalidAmount
	}
	if !validID(actor) || !validID(source) || !validID(destination) {
		return ErrInvalidOperation
	}
	if source == destination {
		return ErrSameAccount
	}
	return nil
}

func (op Operation) Validate() error {
	if err := ValidateMovement(op.InitiatedBy, op.SourceAccountID, op.DestinationAccountID, op.Amount); err != nil {
		return err
	}
	if !validID(op.ID) || op.Currency != RUB || op.CreatedAt.IsZero() {
		return ErrInvalidOperation
	}
	switch op.Type {
	case Transfer, TopUp:
		if op.OriginalOperationID != "" {
			return ErrInvalidOperation
		}
	case Reversal:
		if !validID(op.OriginalOperationID) || op.OriginalOperationID == op.ID {
			return ErrInvalidOperation
		}
	default:
		return ErrInvalidOperation
	}
	return nil
}

// Entries returns the debit first. PostgreSQL assigns the entry IDs on insert.
func (op Operation) Entries() ([2]Entry, error) {
	if err := op.Validate(); err != nil {
		return [2]Entry{}, err
	}
	return [2]Entry{
		{OperationID: op.ID, AccountID: op.SourceAccountID, AmountDelta: -op.Amount, CreatedAt: op.CreatedAt},
		{OperationID: op.ID, AccountID: op.DestinationAccountID, AmountDelta: op.Amount, CreatedAt: op.CreatedAt},
	}, nil
}

// Balances calculates both results without changing the account snapshots.
func (op Operation) Balances(source, destination Account) (int64, int64, error) {
	entries, err := op.Entries()
	if err != nil {
		return 0, 0, err
	}
	sourceType := "user"
	if op.Type == TopUp {
		sourceType = "system"
	}
	if source.ID != entries[0].AccountID || destination.ID != entries[1].AccountID ||
		source.Type != sourceType || destination.Type != "user" ||
		source.Currency != RUB || destination.Currency != RUB {
		return 0, 0, ErrInvalidOperation
	}
	debit, err := source.after(entries[0].AmountDelta)
	if err != nil {
		return 0, 0, err
	}
	credit, err := destination.after(entries[1].AmountDelta)
	if err != nil {
		return 0, 0, err
	}
	return debit, credit, nil
}

func (a Account) after(delta int64) (int64, error) {
	floor, ceiling := int64(0), MaxUserBalance
	if a.Type == "system" {
		floor, ceiling = -MaxSystemBalance, MaxSystemBalance
	}
	// Check the starting range first so both differences fit in int64.
	// Never negate delta: it could be MinInt64.
	if a.Balance < floor || a.Balance > ceiling || delta > ceiling-a.Balance {
		return 0, ErrBalanceLimit
	}
	if delta < floor-a.Balance {
		if a.Type == "user" {
			return 0, ErrInsufficientFunds
		}
		return 0, ErrBalanceLimit
	}
	return a.Balance + delta, nil
}
