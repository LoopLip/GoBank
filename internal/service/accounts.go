package service

import (
	"context"

	"github.com/LoopLip/GoBank/internal/domain"
)

type AccountStore interface {
	Open(context.Context, string) (domain.Account, error)
	Owned(context.Context, string, string) (domain.Account, error)
	List(context.Context, string, int, int) ([]domain.Account, error)
}

type Accounts struct{ store AccountStore }

func NewAccounts(store AccountStore) *Accounts { return &Accounts{store} }

func (s *Accounts) Open(ctx context.Context, owner string) (domain.Account, error) {
	return s.store.Open(ctx, owner)
}

func (s *Accounts) Get(ctx context.Context, owner, id string) (domain.Account, error) {
	a, err := s.store.Owned(ctx, owner, id)
	if err != nil {
		return domain.Account{}, err
	}
	if a.UserID != owner || a.Type != "user" || a.ID != id {
		return domain.Account{}, domain.ErrAccountMissing
	}
	return a, nil
}

func (s *Accounts) List(ctx context.Context, owner string, limit, offset int) ([]domain.Account, error) {
	if limit < 1 || limit > 100 || offset < 0 {
		return nil, domain.ErrInvalidPage
	}
	return s.store.List(ctx, owner, limit, offset)
}
