package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMonitoring(t *testing.T) {
	var c Counters
	for range 10 {
		c.Login(false)
	}
	c.Protocol("blog", "token", false, time.Second)
	c.Protocol("person@example.org", "token", false, time.Second)
	w := httptest.NewRecorder()
	c.ServeHTTP(w, nil)
	text := w.Body.String()
	for _, v := range []string{"flint_login_failure_bursts_total 1", `flint_protocol_errors_total{client_id="blog",stage="token"} 1`} {
		if !strings.Contains(text, v) {
			t.Fatal(v)
		}
	}
	if strings.Contains(text, "flint_mail_") || strings.Contains(text, "flint_event_") {
		t.Fatal("server reported worker metrics")
	}
	if strings.Contains(text, "person") {
		t.Fatal("invalid label")
	}
}
