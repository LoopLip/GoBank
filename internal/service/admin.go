package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LoopLip/GoBank/internal/domain"
)

type AdminStore interface {
	MovementStore
	IsAdmin(context.Context, pgx.Tx, string) (bool, error)
	SystemAccount(context.Context, pgx.Tx) (string, error)
	LockOriginal(context.Context, pgx.Tx, string) (domain.Operation, bool, error)
}

type AdminMovements struct {
	runner TransactionRunner
	ledger AdminStore
}

func NewAdminMovements(runner TransactionRunner, ledger AdminStore) *AdminMovements {
	return &AdminMovements{runner, ledger}
}

func (s *AdminMovements) TopUp(ctx context.Context, actor, account string, amount int64, key string) (MovementResult, error) {
	return s.execute(ctx, domain.Operation{Type: domain.TopUp, InitiatedBy: actor, DestinationAccountID: account, Amount: amount}, key)
}

func (s *AdminMovements) Reverse(ctx context.Context, actor, original, key string) (MovementResult, error) {
	return s.execute(ctx, domain.Operation{Type: domain.Reversal, InitiatedBy: actor, OriginalOperationID: original}, key)
}

func (s *AdminMovements) execute(ctx context.Context, request domain.Operation, key string) (MovementResult, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return MovementResult{}, fmt.Errorf("allocate operation ID: %w", err)
	}
	request.ID = id.String()
	request.Currency = domain.RUB
	reservation, err := domain.ReserveAdmin(request, key)
	if err != nil {
		return MovementResult{}, err
	}
	var result MovementResult
	err = s.runner.Write(ctx, func(ctx context.Context, tx pgx.Tx) error {
		allowed, err := s.ledger.IsAdmin(ctx, tx, request.InitiatedBy)
		if err != nil {
			return err
		}
		if !allowed {
			return domain.ErrForbidden
		}
		prior, err := s.ledger.Reserve(ctx, tx, reservation)
		if err != nil {
			return err
		}
		if prior != nil {
			result = MovementResult{Operation: *prior, Replayed: true}
			return nil
		}
		op := request
		if err := s.resolve(ctx, tx, &op); err != nil {
			return err
		}
		from, to, at, err := s.ledger.LockPair(ctx, tx, op.SourceAccountID, op.DestinationAccountID)
		if err != nil {
			return err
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
		return MovementResult{}, fmt.Errorf("%s: %w", request.Type, err)
	}
	return result, nil
}

func (s *AdminMovements) resolve(ctx context.Context, tx pgx.Tx, op *domain.Operation) error {
	if op.Type == domain.TopUp {
		system, err := s.ledger.SystemAccount(ctx, tx)
		if err != nil {
			return err
		}
		if op.DestinationAccountID == system {
			return domain.ErrAccountMissing
		}
		op.SourceAccountID = system
		return nil
	}
	original, reversed, err := s.ledger.LockOriginal(ctx, tx, op.OriginalOperationID)
	if err != nil {
		return err
	}
	if original.Type != domain.Transfer {
		return domain.ErrReversalNotAllowed
	}
	if reversed {
		return domain.ErrAlreadyReversed
	}
	op.SourceAccountID = original.DestinationAccountID
	op.DestinationAccountID = original.SourceAccountID
	op.Amount = original.Amount
	return nil
}
