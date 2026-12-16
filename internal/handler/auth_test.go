package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLimitAuth(t *testing.T) {
	h := limitAuth()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for i := range 22 {
		req := httptest.NewRequest("POST", "/", nil)
		req.Header.Set("X-Forwarded-For", "192.0.2.1")
		if i == 20 {
			req.Header.Set("X-Forwarded-For", "192.0.2.2")
		}
		if i == 21 {
			req.RemoteAddr = "192.0.2.3:1234"
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		want := 204
		if i == 20 {
			want = 429
		}
		if w.Code != want {
			t.Fatalf("request %d got %d", i, w.Code)
		}
	}
}
