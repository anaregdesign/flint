package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWorkerRoutes(t *testing.T) {
	h := routes(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/livez", 404}, {"GET", "/readyz", 404},
		{"POST", "/livez", 404}, {"POST", "/push/mail.auth", 401},
		{"GET", "/", 404}, {"GET", "/.well-known/openid-configuration", 404},
		{"POST", "/wake", 404}, {"POST", "/token", 404}, {"POST", "/admin", 404},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.want {
			t.Errorf("%s %s %d", tc.method, tc.path, w.Code)
		}
	}
}
