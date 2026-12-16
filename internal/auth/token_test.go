package auth

import (
	"crypto/rand"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/LoopLip/GoBank/internal/config"
	"github.com/LoopLip/GoBank/internal/domain"
)

func TestTokens(t *testing.T) {
	cfg := config.JWT{Issuer: "test", Secret: rand.Text() + rand.Text(), TTL: time.Minute}
	tokens := NewTokens(cfg)
	user := domain.User{ID: uuid.NewString(), Role: domain.RoleUser}
	raw, err := tokens.Issue(user)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := tokens.Verify(raw)
	if err != nil || claims.Subject != user.ID || claims.Role != user.Role {
		t.Fatal("round trip failed")
	}
	for name, change := range map[string]func(*Claims){
		"no expiration": func(c *Claims) { c.ExpiresAt = nil },
		"no issuance":   func(c *Claims) { c.IssuedAt = nil },
		"future":        func(c *Claims) { c.IssuedAt = jwt.NewNumericDate(time.Now().Add(30 * time.Second)) },
		"expired": func(c *Claims) {
			c.IssuedAt = jwt.NewNumericDate(time.Now().Add(-2 * time.Minute))
			c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
		},
		"issuer":  func(c *Claims) { c.Issuer = "other" },
		"role":    func(c *Claims) { c.Role = "root" },
		"subject": func(c *Claims) { c.Subject = "invalid" },
	} {
		t.Run(name, func(t *testing.T) {
			c := claims
			change(&c)
			bad, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(cfg.Secret))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tokens.Verify(bad); err == nil {
				t.Fatal("invalid claims accepted")
			}
		})
	}
	for _, tc := range []struct {
		method jwt.SigningMethod
		key    any
	}{
		{jwt.SigningMethodHS384, []byte(cfg.Secret)},
		{jwt.SigningMethodHS256, []byte(rand.Text() + rand.Text())},
		{jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType},
	} {
		bad, err := jwt.NewWithClaims(tc.method, claims).SignedString(tc.key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tokens.Verify(bad); err == nil {
			t.Fatal("invalid signature accepted")
		}
	}
}
