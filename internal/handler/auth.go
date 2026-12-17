package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/time/rate"

	"github.com/LoopLip/GoBank/internal/auth"
	"github.com/LoopLip/GoBank/internal/domain"
	"github.com/LoopLip/GoBank/internal/service"
)

type identityKey struct{}

func Identity(ctx context.Context) (auth.Claims, bool) {
	c, ok := ctx.Value(identityKey{}).(auth.Claims)
	return c, ok
}

func Authenticate(tokens auth.Tokens) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := r.Header.Values("Authorization")
			if len(header) == 1 {
				scheme, raw, ok := strings.Cut(header[0], " ")
				if ok && strings.EqualFold(scheme, "Bearer") && len(raw) <= 4096 {
					if claims, err := tokens.Verify(raw); err == nil {
						ctx := context.WithValue(r.Context(), identityKey{}, claims)
						next.ServeHTTP(w, r.WithContext(ctx))
						return
					}
				}
			}
			unauthorized(w)
		})
	}
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	fail(w, 401, "UNAUTHORIZED", "Authentication required")
}

func AdminOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, ok := Identity(r.Context())
		if !ok {
			unauthorized(w)
			return
		}
		if claims.Role != domain.RoleAdmin {
			fail(w, 403, "FORBIDDEN", "Administrator role required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(w, 415, "UNSUPPORTED_MEDIA_TYPE", "Expected application/json")
		return false
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err = dec.Decode(dst)
	if err == nil {
		err = dec.Decode(new(any))
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		fail(w, 413, "CONTENT_TOO_LARGE", "Request body too large")
	} else {
		fail(w, 400, "VALIDATION_ERROR", "Invalid JSON body")
	}
	return false
}

func userError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		fail(w, 400, "VALIDATION_ERROR", "Invalid email or password format")
	case errors.Is(err, domain.ErrEmailTaken):
		fail(w, 409, "EMAIL_ALREADY_EXISTS", "Email already registered")
	case errors.Is(err, domain.ErrCredentials):
		fail(w, 401, "INVALID_CREDENTIALS", "Invalid email or password")
	case errors.Is(err, domain.ErrUserMissing):
		unauthorized(w)
	default:
		unavailable(w)
	}
}

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func rejectQuery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			fail(w, 400, "VALIDATION_ERROR", "No query parameters supported")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func UserRoutes(r chi.Router, users *service.Users, tokens auth.Tokens) {
	r.Route("/api/v1/auth", func(r chi.Router) {
		r.Use(limitAuth(), rejectQuery)
		r.Post("/register", func(w http.ResponseWriter, r *http.Request) {
			var input credentials
			if !decode(w, r, &input) {
				return
			}
			user, err := users.Register(r.Context(), input.Email, input.Password)
			if err != nil {
				userError(w, err)
				return
			}
			respond(w, 201, user)
		})
		r.Post("/login", func(w http.ResponseWriter, r *http.Request) {
			var input credentials
			if !decode(w, r, &input) {
				return
			}
			token, err := users.Login(r.Context(), input.Email, input.Password)
			if err != nil {
				userError(w, err)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			respond(w, 200, map[string]string{"access_token": token, "token_type": "Bearer"})
		})
	})
	r.With(Authenticate(tokens), rejectQuery).Get("/api/v1/users/me", func(w http.ResponseWriter, r *http.Request) {
		claims, _ := Identity(r.Context())
		user, err := users.Current(r.Context(), claims.Subject)
		if err != nil {
			userError(w, err)
			return
		}
		respond(w, 200, user)
	})
}

// Local limiter keyed by the direct peer. Forget idle peers and bound memory.
func limitAuth() func(http.Handler) http.Handler {
	type peer struct {
		bucket *rate.Limiter
		seen   time.Time
	}
	peers := make(map[string]*peer)
	var mu sync.Mutex
	sweep := time.Now()
	allow := func(ip string) bool {
		mu.Lock()
		defer mu.Unlock()
		now := time.Now()
		if now.After(sweep) {
			for k, p := range peers {
				if now.Sub(p.seen) > 5*time.Minute {
					delete(peers, k)
				}
			}
			sweep = now.Add(time.Minute)
		}
		p := peers[ip]
		if p == nil {
			if len(peers) >= 10000 {
				return false
			}
			p = &peer{bucket: rate.NewLimiter(rate.Every(3*time.Second), 20)}
			peers[ip] = p
		}
		p.seen = now
		return p.bucket.Allow()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				ip = r.RemoteAddr
			}
			if !allow(ip) {
				fail(w, 429, "RATE_LIMITED", "Too many requests")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
