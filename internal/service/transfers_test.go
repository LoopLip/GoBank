package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LoopLip/GoBank/internal/domain"
)

type transferFixture struct {
	source, destination         domain.Account
	lockErr, postErr, commitErr error
	posted                      bool
	spent                       int64
	spentErr                    error
}

func (f *transferFixture) Spent(context.Context, pgx.Tx, string, time.Time) (int64, error) {
	return f.spent, f.spentErr
}

func (f *transferFixture) Reserve(context.Context, pgx.Tx, domain.Reservation) (*domain.Operation, error) {
	return nil, nil
}

func (f *transferFixture) Write(ctx context.Context, fn func(context.Context, pgx.Tx) error) error {
	if err := fn(ctx, nil); err != nil {
		return err
	}
	return f.commitErr
}

func (f *transferFixture) LockPair(context.Context, pgx.Tx, string, string) (domain.Account, domain.Account, time.Time, error) {
	return f.source, f.destination, time.Now().UTC(), f.lockErr
}

func (f *transferFixture) Post(context.Context, pgx.Tx, domain.Operation, int64, int64) error {
	f.posted = true
	return f.postErr
}

func TestTransferFailure(t *testing.T) {
	actor, from, to := uuid.NewString(), uuid.NewString(), uuid.NewString()
	failure := errors.New("database failure")
	for _, tc := range []struct {
		name   string
		amount int64
		want   error
		posted bool
	}{
		{"below configured minimum", 9, domain.ErrInvalidAmount, false},
		{"above configured maximum", 101, domain.ErrInvalidAmount, false},
		{"lock", 10, failure, false},
		{"max balance", 10, domain.ErrBalanceLimit, false},
		{"spent query", 10, failure, false},
		{"daily limit", 10, domain.ErrDailyLimit, false},
		{"lowered limit", 10, domain.ErrDailyLimit, false},
		{"post", 10, failure, true},
		{"commit", 100, failure, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &transferFixture{
				source:      domain.Account{ID: from, UserID: actor, Type: "user", Currency: domain.RUB, Balance: 100},
				destination: domain.Account{ID: to, UserID: actor, Type: "user", Currency: domain.RUB},
			}
			switch tc.name {
			case "spent query":
				f.spentErr = failure
			case "daily limit":
				f.spent = 91
			case "lowered limit":
				f.spent = 101
			case "lock":
				f.lockErr = failure
			case "max balance":
				f.destination.Balance = domain.MaxUserBalance
			case "post":
				f.postErr = failure
			case "commit":
				f.commitErr = failure
			}
			op, err := NewTransfers(f, f, domain.TransferLimits{MinAmount: 10, MaxAmount: 100, DailyLimit: 100}).Transfer(t.Context(), actor, from, to, tc.amount, "request")
			if !errors.Is(err, tc.want) || op != (MovementResult{}) || f.posted != tc.posted {
				t.Fatalf("error %v, posted %v, result %v", err, f.posted, op)
			}
		})
	}
}
