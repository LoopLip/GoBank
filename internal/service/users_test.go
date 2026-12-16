package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/LoopLip/GoBank/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

func TestCreate(t *testing.T) {
	insert := func(_ context.Context, email, hash string) (domain.User, error) {
		if email != "test@example.org" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(strings.Repeat("я", 36))) != nil {
			t.Fatal("invalid stored credentials")
		}
		return domain.User{}, nil
	}
	if _, err := create(t.Context(), " Test@Example.org ", strings.Repeat("я", 36), insert); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ email, password string }{
		{"bad", "longEnough"}, {"Name <a@example.org>", "longEnough"},
		{"a@example.org", "short"}, {"a@example.org", strings.Repeat("я", 37)},
		{"a@example.org", "        "},
	} {
		if _, err := create(t.Context(), tc.email, tc.password, insert); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatal("accepted invalid input")
		}
	}
}
