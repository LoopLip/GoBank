package service

import (
	"context"
	"errors"
	"testing"

	"github.com/LoopLip/GoBank/internal/domain"
)

type accountStub struct {
	AccountStore
	result domain.Account
}

func (s accountStub) Owned(context.Context, string, string) (domain.Account, error) {
	return s.result, nil
}

func TestAccountAccess(t *testing.T) {
	for _, a := range []domain.Account{
		{ID: "a", UserID: "other", Type: "user"},
		{ID: "a", UserID: "owner", Type: "system"},
		{ID: "b", UserID: "owner", Type: "user"},
	} {
		s := NewAccounts(accountStub{result: a})
		got, err := s.Get(t.Context(), "owner", "a")
		if !errors.Is(err, domain.ErrAccountMissing) || got != (domain.Account{}) {
			t.Fatal("unexpected account visible")
		}
	}
}

func TestAccountPageBounds(t *testing.T) {
	for _, p := range [][2]int{{0, 0}, {101, 0}, {1, -1}} {
		_, err := NewAccounts(nil).List(t.Context(), "owner", p[0], p[1])
		if !errors.Is(err, domain.ErrInvalidPage) {
			t.Fatal(p)
		}
	}
}
