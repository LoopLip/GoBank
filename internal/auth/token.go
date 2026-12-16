package auth

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/LoopLip/GoBank/internal/config"
	"github.com/LoopLip/GoBank/internal/domain"
)

type Claims struct {
	jwt.RegisteredClaims
	Role string `json:"role"`
}

type Tokens struct{ cfg config.JWT }

func NewTokens(cfg config.JWT) Tokens { return Tokens{cfg} }

func (t Tokens) Issue(user domain.User) (string, error) {
	now := time.Now()
	claims := Claims{RegisteredClaims: jwt.RegisteredClaims{
		Subject: user.ID, Issuer: t.cfg.Issuer, IssuedAt: jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(t.cfg.TTL)),
	}, Role: user.Role}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(t.cfg.Secret))
}

func (t Tokens) Verify(raw string) (Claims, error) {
	var c Claims
	token, err := jwt.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return []byte(t.cfg.Secret), nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(t.cfg.Issuer),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithStrictDecoding())
	if err != nil || !token.Valid || c.IssuedAt == nil || c.ExpiresAt == nil ||
		!c.ExpiresAt.After(c.IssuedAt.Time) || (c.Role != domain.RoleAdmin && c.Role != domain.RoleUser) {
		return Claims{}, errors.New("invalid token")
	}
	id, err := uuid.Parse(c.Subject)
	if err != nil || id == uuid.Nil || id.String() != c.Subject {
		return Claims{}, errors.New("invalid subject")
	}
	return c, nil
}
