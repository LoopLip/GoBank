package service

import (
	"context"
	"crypto/rand"
	"errors"
	"net/mail"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/domain"
)

type UserStore interface {
	Insert(context.Context, string, string) (domain.User, error)
	Credentials(context.Context, string) (domain.User, string, error)
	ByID(context.Context, string) (domain.User, error)
}

type Users struct {
	store  UserStore
	tokens auth.Tokens
	dummy  []byte
}

func NewUsers(store UserStore, tokens auth.Tokens) (*Users, error) {
	// Unknown addresses must still incur one bcrypt comparison.
	dummy, err := bcrypt.GenerateFromPassword([]byte(rand.Text()), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	return &Users{store, tokens, dummy}, nil
}

func normalize(email string) (string, bool) {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) > 254 {
		return "", false
	}
	addr, err := mail.ParseAddress(email)
	return email, err == nil && addr.Address == email
}

func create(ctx context.Context, email, password string, insert func(context.Context, string, string) (domain.User, error)) (domain.User, error) {
	email, ok := normalize(email)
	if !ok || len(password) > 72 || utf8.RuneCountInString(password) < 8 || strings.TrimSpace(password) == "" {
		return domain.User{}, domain.ErrInvalidInput
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return domain.User{}, err
	}
	return insert(ctx, email, string(hash))
}

func (s *Users) Register(ctx context.Context, email, password string) (domain.User, error) {
	return create(ctx, email, password, s.store.Insert)
}

type AdminWriter interface {
	InsertAdmin(context.Context, string, string) (domain.User, error)
}

func CreateAdmin(ctx context.Context, store AdminWriter, email, password string) (domain.User, error) {
	return create(ctx, email, password, store.InsertAdmin)
}

func (s *Users) Login(ctx context.Context, email, password string) (string, error) {
	email, ok := normalize(email)
	if !ok || len(password) > 72 || password == "" {
		return "", domain.ErrCredentials
	}
	user, hash, err := s.store.Credentials(ctx, email)
	if errors.Is(err, domain.ErrUserMissing) {
		_ = bcrypt.CompareHashAndPassword(s.dummy, []byte(password))
		return "", domain.ErrCredentials
	}
	if err != nil {
		return "", err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return "", domain.ErrCredentials
	}
	return s.tokens.Issue(user)
}

func (s *Users) Current(ctx context.Context, id string) (domain.User, error) {
	return s.store.ByID(ctx, id)
}
