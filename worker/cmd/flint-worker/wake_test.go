package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
	"github.com/anaregdesign/flint/core/wake"
)

func TestWakeOnlyEmptyAuthenticatedPost(t *testing.T) {
	for _, tc := range []struct {
		method, path, body string
		auth               []string
		want               int
	}{
		{"GET", "/wake", "", nil, 405},
		{"POST", "/wake", "", nil, 401},
		{"POST", "/wake", "", []string{"Bearer push"}, 401},
		{"POST", "/wake", "", []string{"Bearer wake", "Bearer wake"}, 401},
		{"POST", "/wake?key=job", "", []string{"Bearer wake"}, 400},
		{"POST", "/wake", "job", []string{"Bearer wake"}, 400},
		{"POST", "/w%61ke", "", []string{"Bearer wake"}, 404},
		{"POST", "/wake", "", []string{"Bearer wake"}, 204},
	} {
		s := wake.New()
		h := wakeHandler(http.NotFoundHandler(), "wake", s)
		w := httptest.NewRecorder()
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		for _, v := range tc.auth {
			r.Header.Add("Authorization", v)
		}
		h.ServeHTTP(w, r)
		if w.Code != tc.want || s.Pending() != (tc.want == 204) {
			t.Errorf("%s: %d wake=%v", tc.path, w.Code, s.Pending())
		}
	}
}

func TestStartupWakeAndPageExclusion(t *testing.T) {
	// A held gate represents an in-progress Push page. Startup must wait,
	// while another Push may leave immediately on deadline.
	r := &reconciler{Service: &identity.Service{Now: time.Now}, gate: make(chan struct{}, 1)}
	r.gate <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.ReconcileSince(ctx, nil, time.Time{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Push wait: %v", err)
	}
	s := wake.New()
	started := make(chan struct{})
	r.Service.Now = func() time.Time { close(started); return time.Now() }
	r.signal = s
	stop := r.start(t.Context(), nil)
	defer stop()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no startup wake")
	}
	if s.Pending() {
		t.Fatal("startup not taken")
	}
	s.Offer()
	if !s.Pending() {
		t.Fatal("concurrent wake lost")
	}
}

// No jobs are returned. Embedding only supplies the unused Publisher methods.
type emptyPublisher struct{ identity.Publisher }
type scanProbe struct {
	identity.Store
	walk    chan time.Time
	initial time.Time
}

func (s scanProbe) DuePage(ctx context.Context, cutoff time.Time, token string, _ int) ([]string, string, error) {
	select {
	case s.walk <- cutoff:
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	if token == "" && cutoff.Equal(s.initial) {
		return nil, "second", nil
	}
	return nil, "", nil
}

func TestAssignmentAndStartupResumeThroughFreshCutoff(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	s := &identity.Service{Store: teststore.New(), History: "test", Issuer: "https://id.example", Now: func() time.Time { return now },
		ReceiptTTL: time.Hour, ClientIDsTx: func(*identity.Tx) ([]string, error) { return nil, nil }}
	for _, step := range []func(context.Context) error{func(ctx context.Context) error { return s.BeginBootstrap(ctx, "") }, s.InitAdminCount, s.ReconcileJobs, s.FinishBootstrap} {
		if err := step(ctx); err != nil {
			t.Fatal(err)
		}
	}
	probe := scanProbe{s.Store, make(chan time.Time, 4), now}
	s.Store = probe
	r := &reconciler{Service: s, signal: wake.New(), gate: make(chan struct{}, 1)}
	old := now
	more, err := r.ReconcileSince(ctx, emptyPublisher{}, old)
	if err != nil || !more || !r.signal.Pending() {
		t.Fatalf("assignment %t %v", more, err)
	}
	now = now.Add(time.Second)
	stop := r.start(ctx, emptyPublisher{})
	defer stop()
	for i, want := range []time.Time{old, old, now} {
		select {
		case got := <-probe.walk:
			if !got.Equal(want) {
				t.Fatalf("page %d changed cutoff", i)
			}
		case <-time.After(time.Second):
			t.Fatal("missing scan page", i)
		}
	}
}
