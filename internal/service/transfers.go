package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LoopLip/GoBank/internal/domain"
)

type TransactionRunner interface {
	Write(context.Context, func(context.Context, pgx.Tx) error) error
}

type MovementStore interface {
	Reserve(context.Context, pgx.Tx, domain.Reservation) (*domain.Operation, error)
	LockPair(context.Context, pgx.Tx, string, string) (domain.Account, domain.Account, time.Time, error)
	Post(context.Context, pgx.Tx, domain.Operation, int64, int64) error
}

type Transfers struct {
	runner               TransactionRunner
	ledger               MovementStore
	minAmount, maxAmount int64
}

func NewTransfers(runner TransactionRunner, ledger MovementStore, minAmount, maxAmount int64) *Transfers {
	return &Transfers{runner, ledger, minAmount, maxAmount}
}

type MovementResult struct {
	domain.Operation
	Replayed bool
}

// Transfer accepts the authenticated actor separately from the account IDs.
// A result is usable only after the runner has confirmed the commit.
func (s *Transfers) Transfer(ctx context.Context, actor, source, destination string, amount int64, key string) (MovementResult, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return MovementResult{}, fmt.Errorf("allocate operation ID: %w", err)
	}
	op := domain.Operation{ID: id.String(), Type: domain.Transfer, InitiatedBy: actor,
		SourceAccountID: source, DestinationAccountID: destination, Amount: amount, Currency: domain.RUB}
	reservation, err := domain.ReserveTransfer(op, key)
	if err != nil {
		return MovementResult{}, err
	}
	var result MovementResult
	err = s.runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
		prior, err := s.ledger.Reserve(ctx, tx, reservation)
		if err != nil {
			return err
		}
		if prior != nil {
			result = MovementResult{Operation: *prior, Replayed: true}
			return nil
		}
		if amount < s.minAmount || amount > s.maxAmount {
			return domain.ErrInvalidAmount
		}
		from, to, at, err := s.ledger.LockPair(ctx, tx, source, destination)
		if err != nil {
			return err
		}
		if from.UserID != actor || from.Type != "user" || to.Type != "user" {
			return domain.ErrAccountMissing
		}
		op.CreatedAt = at
		debit, credit, err := op.Balances(from, to)
		if err != nil {
			return err
		}
		if err := s.ledger.Post(ctx, tx, op, debit, credit); err != nil {
			return err
		}
		result = MovementResult{Operation: op}
		return nil
	})
	if err != nil {
		return MovementResult{}, fmt.Errorf("transfer: %w", err)
	}
	return result, nil
}
