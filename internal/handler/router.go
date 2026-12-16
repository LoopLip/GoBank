package handler

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

const maxBody = 1 << 20

type Problem struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	respond(w, status, Problem{code, message, w.Header().Get("X-Request-ID")})
}

func unavailable(w http.ResponseWriter) {
	fail(w, 503, "SERVICE_UNAVAILABLE", "Service unavailable")
}

func Router(log *slog.Logger, timeout time.Duration, ping func(context.Context) error) *chi.Mux {
	r := chi.NewRouter()
	r.Use(requests(log, timeout))
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) { fail(w, 404, "NOT_FOUND", "Route not found") })
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) { fail(w, 405, "METHOD_NOT_ALLOWED", "Method not allowed") })
	r.Get("/health/live", func(w http.ResponseWriter, _ *http.Request) {
		respond(w, 200, map[string]string{"status": "live"})
	})
	r.Get("/health/ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if ping == nil || ping(ctx) != nil || ctx.Err() != nil {
			unavailable(w)
			return
		}
		respond(w, 200, map[string]string{"status": "ready"})
	})
	return r
}

func requests(log *slog.Logger, timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			id := rand.Text()
			w.Header().Set("X-Request-ID", id)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			out := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			defer func() {
				failed := recover() != nil
				if failed && out.Status() == 0 {
					fail(out, 500, "INTERNAL_ERROR", "Internal server error")
				}
				if ctx.Err() == context.DeadlineExceeded && out.Status() == 0 {
					unavailable(out)
				}
				route := chi.RouteContext(ctx).RoutePattern()
				level := slog.LevelInfo
				if failed || out.Status() >= 500 {
					level = slog.LevelError
				}
				log.Log(ctx, level, "http request", "request_id", id, "method", r.Method, "route", route, "status_code", out.Status(), "duration", time.Since(start), "panic", failed)
			}()
			if r.ContentLength > maxBody {
				fail(out, 413, "CONTENT_TOO_LARGE", "Request body too large")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
			next.ServeHTTP(out, r.WithContext(ctx))
		})
	}
}
