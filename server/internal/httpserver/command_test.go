package httpserver_test

import (
	"context"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/server/internal/httpserver"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type capture struct {
	jobs []identity.Command
	err  error
}

func (c *capture) PublishCommand(_ context.Context, j identity.Command) (string, error) {
	c.jobs = append(c.jobs, j)
	return "published", c.err
}

type readOnly struct {
	identity.Store
	t *testing.T
}

func (ro readOnly) Apply(ctx context.Context, xs []identity.Change) error {
	for _, x := range xs {
		if x.Kind != "check" {
			ro.t.Fatalf("Server attempted a %s after selecting Publish", x.Kind)
		}
	}
	return ro.Store.Apply(ctx, xs)
}
func TestOnlyPublisherWrites(t *testing.T) {
	s := service(t)
	browserProvider(t, s)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	pub := new(capture)
	s.Commands = pub
	s.Store = readOnly{s.Store, t}
	h, err := httpserver.New(s, nil, dir, "operator", "metrics")
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, key string, status int) {
		req := httptest.NewRequest(http.MethodPost, s.Issuer+path, strings.NewReader(`{"email":"test@example.org"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", s.Issuer)
		req.Header.Set("Idempotency-Key", key)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != status || res.Header().Get("Flint-Operation-Receipt") != "" || res.Header().Get("Idempotency-Key") != "" || strings.Contains(res.Body.String(), "example.org") {
			t.Fatalf("%s %d %s", path, res.Code, res.Body)
		}
	}
	post("/api/signup", "bad", 400)
	post("/api/signup", "0123456789abcdef", 202)
	post("/api/recovery", "0123456789abcde1", 202)
	pub.err = identity.ErrUnknown
	post("/api/signup", "0123456789abcde2", 503)
	if len(pub.jobs) != 3 || len(pub.jobs[0].Effects) != 1 || len(pub.jobs[1].Effects) != 0 {
		t.Fatal("wrong durable inputs")
	}
}

func TestOperationReceipt(t *testing.T) {
	s := service(t)
	browserProvider(t, s)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	s.Commands = new(capture)
	h, err := httpserver.New(s, nil, dir, "operator", "metrics")
	if err != nil {
		t.Fatal(err)
	}
	_, r := s.WithRequest(t.Context(), "operator", "1234567890123456")
	tx := s.Begin(t.Context())
	op := identity.Operation{Digest: "expected", Publication: "published", Applied: true}
	if err := tx.Create(r.ID, op, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	read := func(token, receipt string, status int, want string) {
		req := httptest.NewRequest("POST", s.Issuer+"/operator/operation", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", r.Key)
		req.Header.Set("Flint-Operation-Receipt", receipt)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != status || !strings.Contains(res.Body.String(), want) {
			t.Fatalf("status %d %q", res.Code, res.Body)
		}
	}
	exact := identity.Key("result", op.Digest, op.Publication)
	read("operator", exact, 200, "applied")
	read("operator", identity.Key("result", "another", op.Publication), 200, "unknown")
	read("operator", identity.Key("result", op.Digest, "other-lane"), 200, "unknown")
	read("operator", "", 400, "invalid")
	read("wrong", exact, 403, "")
}
