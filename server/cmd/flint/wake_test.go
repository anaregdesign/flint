package main

import (
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/wake"
	"github.com/anaregdesign/flint/server/internal/config"
)

func TestWakeDispatcher(t *testing.T) {
	received := make(chan struct{}, 2)
	var redirects atomic.Int32
	worker := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wake" {
			redirects.Add(1)
			return
		}
		if r.Method != "POST" || r.ContentLength != 0 || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer separate" {
			t.Error("unexpected hint")
		}
		received <- struct{}{}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer worker.Close()
	roots := x509.NewCertPool()
	roots.AddCert(worker.Certificate())
	s := wake.New()
	s.Commit(true, true)
	stop := startWake(t.Context(), s, config.Runtime{WorkerURL: worker.URL, WakeToken: "separate", WakeRoots: roots})
	defer stop()
	for i := range 2 {
		if i == 1 {
			s.Commit(true, true)
		}
		select {
		case <-received:
		case <-time.After(3 * time.Second):
			t.Fatal("missing wake")
		}
	}
	if redirects.Load() != 0 {
		t.Fatal("redirect followed")
	}
}
