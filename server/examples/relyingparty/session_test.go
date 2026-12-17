package relyingparty

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRevocationBoundary(t *testing.T) {
	ctx := t.Context()
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	user := Principal{"https://id.example", "A"}
	calls := 0
	delay := time.Duration(0)
	body := `{"sub":"A"}`
	status := 200
	client := transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://id.example/userinfo" || r.Header.Get("Authorization") != "Bearer test" {
			t.Fatal("wrong destination or credential")
		}
		now = now.Add(delay)
		return &http.Response{Header: http.Header{"Content-Type": {"application/json"}, "Location": {"https://elsewhere.example/"}}, StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	open := func() *Session {
		t.Helper()
		s, err := begin(ctx, user.Issuer, user, "test", now.Add(2*time.Minute), client, clock)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	now = now.Add(freshness - time.Nanosecond)
	if who, ok := s.Authorize(ctx, false); !ok || who != user || calls != 1 {
		t.Fatal("positive read cache")
	}
	now = now.Add(time.Nanosecond)
	status = 503
	if _, ok := s.Authorize(ctx, false); ok || calls != 2 {
		t.Fatal("stale data accepted at cutoff")
	}
	status = 200
	if _, ok := s.Authorize(ctx, true); ok || calls != 2 {
		t.Fatal("failed session revived")
	}
	s = open()
	status = 401
	if _, ok := s.Authorize(ctx, true); ok {
		t.Fatal("cached authorization on write")
	}
	status = 200
	s = open()
	now = now.Add(10 * time.Second)
	if _, ok := s.Authorize(ctx, false); !ok {
		t.Fatal("valid cached read")
	}
	now = now.Add(-time.Second)
	if _, ok := s.Authorize(ctx, false); ok {
		t.Fatal("backward clock")
	}
	s = open()
	delay = freshness
	if _, ok := s.Authorize(ctx, true); ok {
		t.Fatal("delayed response refreshed authority")
	}
	delay = 0
	if _, err := begin(ctx, user.Issuer, user, "test", now, client, clock); err == nil {
		t.Fatal("expired token")
	}
	if _, err := begin(ctx, "https://other.example", user, "test", now.Add(time.Minute), client, clock); err == nil {
		t.Fatal("untrusted issuer")
	}
	for _, bad := range []string{`{}`, `{"sub":"a"}`, `{"sub":"A","sub":"A"}`, `{"SUB":"A"}`, `{"sub":"A"}{}`, `{"sub":"A","label":"` + string([]byte{0xff}) + `"}`} {
		body = bad
		if _, err := begin(ctx, user.Issuer, user, "test", now.Add(time.Minute), client, clock); err == nil {
			t.Fatal("bad subject accepted")
		}
	}
	body = `{"sub":"A"}`
	status = 302
	if _, err := begin(context.Background(), user.Issuer, user, "test", now.Add(time.Minute), client, clock); err == nil {
		t.Fatal("redirect accepted")
	}
}
