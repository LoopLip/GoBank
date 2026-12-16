package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRoutes(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		status       int
		code         string
	}{
		{"GET", "/health/live", 200, "live"},
		{"GET", "/health/ready", 503, "SERVICE_UNAVAILABLE"},
		{"POST", "/health/live", 405, "METHOD_NOT_ALLOWED"},
		{"GET", "/missing", 404, "NOT_FOUND"},
		{"GET", "/panic", 500, "INTERNAL_ERROR"},
		{"GET", "/large", 413, "CONTENT_TOO_LARGE"},
		{"GET", "/slow", 503, "SERVICE_UNAVAILABLE"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			var logs bytes.Buffer
			r := Router(slog.New(slog.NewJSONHandler(&logs, nil)), time.Second, func(context.Context) error { return errors.New("private") })
			r.Get("/panic", func(http.ResponseWriter, *http.Request) { panic("private") })
			r.Get("/slow", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
			req := httptest.NewRequest(tc.method, tc.path+"?token=private", nil)
			req.Header.Set("X-Request-ID", "private")
			req.Header.Set("Authorization", "private")
			if tc.path == "/large" {
				req.ContentLength = maxBody + 1
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			id := w.Header().Get("X-Request-ID")
			var body map[string]string
			if w.Code != tc.status || id == "" || w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &body) != nil {
				t.Fatalf("invalid response %d %s", w.Code, w.Body)
			}
			if tc.status == 200 {
				if body["status"] != tc.code {
					t.Fatal(body)
				}
			} else if body["code"] != tc.code || body["request_id"] != id || body["message"] == "" {
				t.Fatal(body)
			}
			if !strings.Contains(logs.String(), id) || strings.Contains(logs.String()+w.Body.String(), "private") {
				t.Fatal("unsafe or missing request log")
			}
		})
	}
}

func TestReadiness(t *testing.T) {
	for _, available := range []bool{false, true} {
		var ping func(context.Context) error
		want := 503
		if available {
			ping = func(ctx context.Context) error { return ctx.Err() }
			want = 200
		}
		w := httptest.NewRecorder()
		Router(slog.Default(), time.Second, ping).ServeHTTP(w, httptest.NewRequest("GET", "/health/ready", nil))
		if w.Code != want {
			t.Fatalf("got %d want %d", w.Code, want)
		}
	}
}
