package service

import (
	"context"
	"time"

	"github.com/LoopLip/GoBank/internal/domain"
)

type HistoryStore interface {
	Usage(context.Context, string, string) (int64, time.Time, error)
	Operations(context.Context, string, bool, domain.HistoryFilter) ([]domain.Operation, error)
	Statement(context.Context, string, string, domain.HistoryFilter) ([]domain.StatementEntry, error)
	Users(context.Context, int, int) ([]domain.User, error)
	Accounts(context.Context, int, int) ([]domain.Account, error)
}

type History struct {
	store    HistoryStore
	accounts *Accounts
	policy   domain.TransferLimits
}

func NewHistory(store HistoryStore, accounts *Accounts, policy domain.TransferLimits) *History {
	return &History{store, accounts, policy}
}

func (s *History) Limits(ctx context.Context, actor, id string) (domain.Usage, error) {
	spent, end, err := s.store.Usage(ctx, actor, id)
	if err != nil {
		return domain.Usage{}, err
	}
	return domain.Usage{TransferLimits: s.policy, Spent: spent, Remaining: max(0, s.policy.DailyLimit-spent), ResetsAt: end}, nil
}

func (s *History) Statement(ctx context.Context, actor, id string, f domain.HistoryFilter) ([]domain.StatementEntry, error) {
	if _, err := s.accounts.Get(ctx, actor, id); err != nil {
		return nil, err
	}
	return s.store.Statement(ctx, actor, id, f)
}

func (s *History) Operations(ctx context.Context, actor domain.User, all bool, f domain.HistoryFilter) ([]domain.Operation, error) {
	if all && actor.Role != domain.RoleAdmin {
		return nil, domain.ErrForbidden
	}
	items, err := s.store.Operations(ctx, actor.ID, all, f)
	if err != nil {
		return nil, err
	}
	if f.ID != "" && len(items) == 0 {
		return nil, domain.ErrOperationMissing
	}
	if !all {
		for i := range items {
			items[i].InitiatedBy = ""
			if items[i].Type == domain.TopUp {
				items[i].SourceAccountID = ""
			}
		}
	}
	return items, nil
}

func (s *History) Users(ctx context.Context, actor domain.User, f domain.HistoryFilter) ([]domain.User, error) {
	if actor.Role != domain.RoleAdmin {
		return nil, domain.ErrForbidden
	}
	return s.store.Users(ctx, f.Limit, f.Offset)
}

func (s *History) Accounts(ctx context.Context, actor domain.User, f domain.HistoryFilter) ([]domain.Account, error) {
	if actor.Role != domain.RoleAdmin {
		return nil, domain.ErrForbidden
	}
	return s.store.Accounts(ctx, f.Limit, f.Offset)
}
