package events

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

type signer struct{ t *testing.T }

func (s signer) EventRoutes(*identity.Tx) (map[string]identity.EventRoute, error) { return nil, nil }
func (s signer) SignLogout(client, sub, id string) (string, error) {
	if client != "client" || sub != "subject" || id != "stable" {
		s.t.Fatal("changed logout binding")
	}
	return "signed+logout", nil
}
func (s signer) SignEvent(claims map[string]any) (string, error) {
	if claims["iss"] != "https://issuer" || claims["aud"] != "client" || claims["sub"] != "subject" || claims["jti"] != "stable" {
		s.t.Fatal("changed event binding")
	}
	return "signed-event", nil
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func notice(t *testing.T) identity.Notice {
	t.Helper()
	var n identity.Notice
	if err := json.Unmarshal([]byte(`{"ID":"stable","Kind":"session.revoked","Targets":[{"Client":"client","Subject":"subject"}]}`), &n); err != nil {
		t.Fatal(err)
	}
	n.At = time.Now().UTC()
	n.Deadline = n.At.Add(time.Minute)
	return n
}

func TestDeliver(t *testing.T) {
	s := &identity.Service{Issuer: "https://issuer", Now: time.Now}
	e := New(s, signer{t}).(*eventSender)
	n := notice(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if e.http.Timeout != 5*time.Second || e.http.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("RP policy")
	}
	for _, logout := range []bool{false, true} {
		n.Logout = logout
		kind, body := "application/secevent+jwt", "signed-event"
		if logout {
			kind, body = "application/x-www-form-urlencoded", "logout_token=signed%2Blogout"
		}
		for _, status := range []int{204, 302, 503} {
			e.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				end, ok := r.Context().Deadline()
				b, err := io.ReadAll(r.Body)
				if !ok || !end.Equal(deadline.Add(-4*time.Second)) || r.Method != "POST" || r.Header.Get("Content-Type") != kind || err != nil || string(b) != body {
					t.Fatal("request does not preserve deadline or event")
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			if err := e.Deliver(ctx, n, "https://rp.example/event"); (err == nil) != (status == 204) {
				t.Fatalf("HTTP %d: %v", status, err)
			}
		}
	}
}

func TestRefuseUnsafeDelivery(t *testing.T) {
	e := New(&identity.Service{Issuer: "https://issuer", Now: time.Now}, signer{t}).(*eventSender)
	n := notice(t)
	if err := e.Deliver(t.Context(), n, "https://127.0.0.1:1/"); err == nil {
		t.Fatal("private RP")
	}
	e.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected RP request"); return nil, nil })
	for _, uri := range []string{"http://rp.example", "https://user@rp.example", "https://rp.example#fragment"} {
		if err := e.Deliver(t.Context(), n, uri); err != identity.ErrInvalid {
			t.Errorf("accepted %s", uri)
		}
	}
	n.Deadline = time.Now().Add(4900 * time.Millisecond)
	if err := e.Deliver(t.Context(), n, "https://rp.example"); err != context.DeadlineExceeded {
		t.Fatal("did not reserve time to commit")
	}
}
