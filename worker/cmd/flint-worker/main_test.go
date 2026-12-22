package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWorkerRoutes(t *testing.T) {
	checks := 0
	h := routes(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }), func(ctx context.Context) bool {
		checks++
		if end, ok := ctx.Deadline(); !ok || time.Until(end) > 2*time.Second {
			t.Fatal("unbounded readiness")
		}
		return checks == 1
	})
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/livez", 204}, {"GET", "/readyz", 204}, {"GET", "/readyz", 503},
		{"POST", "/livez", 405}, {"POST", "/push/mail.auth", 401},
		{"GET", "/", 404}, {"GET", "/.well-known/openid-configuration", 404},
		{"POST", "/wake", 404}, {"POST", "/token", 404}, {"POST", "/admin", 404},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.want {
			t.Errorf("%s %s %d", tc.method, tc.path, w.Code)
		}
	}
	if checks != 2 {
		t.Fatalf("readiness calls %d", checks)
	}
}
