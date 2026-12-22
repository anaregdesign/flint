package httpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
)

const suspensionPublication = "suspension-publication"

type suspensionBroker struct {
	commands chan identity.Command
	worker   *identity.Service
}

func (b suspensionBroker) PublishCommand(ctx context.Context, c identity.Command) (string, error) {
	select {
	case b.commands <- c:
		return suspensionPublication, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (b suspensionBroker) deliver(ctx context.Context, c identity.Command, attempt uint32) error {
	delivery := identity.CommandDelivery{PublicationID: suspensionPublication, DeliveryID: fmt.Sprint(attempt),
		DeliveryPosition: identity.DeliveryPosition{Attempt: attempt}}
	checkpoint, ack, err := b.worker.RunCommand(ctx, c, delivery, nil)
	if err != nil || !ack || checkpoint != 0 {
		return fmt.Errorf("attempt %d checkpoint=%d ack=%v: %v", attempt, checkpoint, ack, err)
	}
	return nil
}

// Keep the HTTP request open across Publish. Only the independent Worker
// may suspend the account, and the returned receipt must identify its Apply.
func TestOperatorSuspendCommand(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := identity.SealStore(teststore.New(), make([]byte, 32))
	must(err)
	replica := func() *identity.Service {
		return &identity.Service{CommandMode: true, Store: db, Issuer: "https://issuer.example", History: "operator-test",
			Now: time.Now, AuditTTL: time.Hour, ReceiptTTL: time.Minute, NotificationTTL: time.Hour}
	}
	s := replica()
	must(s.BeginBootstrap(t.Context(), ""))
	must(s.InitAdminCount(t.Context()))
	app := adminApp(t, s)
	worker := replica()
	must(worker.OpenReplica(t.Context()))
	target := identity.Account{ID: identity.Random(), Revision: identity.Random(), Status: "active", Epoch: 7}
	tx := worker.Begin(t.Context())
	must(tx.Create(identity.AccountRef(target.ID), target, time.Time{}))
	must(tx.Commit())
	broker := suspensionBroker{make(chan identity.Command, 1), worker}
	s.Commands = broker
	server := httptest.NewTLSServer(app)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	const token, key = "only-on-the-operator-channel", "operator-suspend-001"
	post := func(path, auth, body, receipt string) *http.Request {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+path, strings.NewReader(body))
		must(err)
		req.Host = strings.TrimPrefix(s.Issuer, "https://")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("Idempotency-Key", key)
		if receipt != "" {
			req.Header.Set("Flint-Operation-Receipt", receipt)
		}
		return req
	}
	checkAccount := func(status string, epoch uint64) {
		t.Helper()
		var a identity.Account
		ok, err := worker.Begin(ctx).Get(identity.AccountRef(target.ID), &a)
		if err != nil || !ok || a.Status != status || a.Epoch != epoch {
			t.Fatalf("account status=%q epoch=%d, want %s %d: %v", a.Status, a.Epoch, status, epoch, err)
		}
	}

	req := post("/operator", token, fmt.Sprintf(`{"action":"suspend","account":%q}`, target.ID), "")
	type result struct {
		res *http.Response
		err error
	}
	finished := make(chan result, 1)
	go func() {
		res, err := server.Client().Do(req)
		finished <- result{res, err}
	}()
	var command identity.Command
	select {
	case command = <-broker.commands:
	case early := <-finished:
		must(early.err)
		early.res.Body.Close()
		t.Fatalf("suspension returned HTTP %d before Publish", early.res.StatusCode)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkAccount("active", target.Epoch)
	_, operation := s.WithRequest(ctx, "operator", key)
	if command.ID != operation.ID || command.Route() != "events" || len(command.Effects) != 0 {
		t.Fatal("expected one operator command even without RP subscriptions")
	}
	if found, err := worker.Begin(ctx).Get(command.ID, nil); err != nil || found {
		t.Fatalf("operation result exists before Worker Apply: %v", err)
	}
	must(broker.deliver(ctx, command, 1))
	checkAccount("suspended", target.Epoch+1)
	got := <-finished
	must(got.err)
	defer got.res.Body.Close()
	var out identity.OperatorResult
	must(json.NewDecoder(got.res.Body).Decode(&out))
	receipt := got.res.Header.Get("Flint-Operation-Receipt")
	if got.res.StatusCode != http.StatusOK || out.ID != target.ID || out.Status != "suspended" || out.Grant != "" ||
		got.res.Header.Get("Flint-Operation-Status") != "completed" || got.res.Header.Get("Idempotency-Key") != key || receipt == "" {
		t.Fatalf("unconfirmed suspension HTTP %d status %q", got.res.StatusCode, out.Status)
	}

	// A lost ACK can cause redelivery without advancing the account epoch again.
	must(broker.deliver(ctx, command, 2))
	checkAccount("suspended", target.Epoch+1)
	for _, test := range []struct {
		auth, receipt string
		code          int
		want          string
	}{
		{"read-metrics", receipt, http.StatusForbidden, "forbidden"},
		{token, identity.Random(), http.StatusOK, `{"status":"unknown"}`},
		{token, receipt, http.StatusOK, `{"status":"completed"}`},
	} {
		res, err := server.Client().Do(post("/operator/operation", test.auth, "", test.receipt))
		must(err)
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		must(err)
		if res.StatusCode != test.code || strings.TrimSpace(string(body)) != test.want {
			t.Fatalf("unexpected operation lookup HTTP %d %q", res.StatusCode, body)
		}
	}
	if len(broker.commands) != 0 {
		t.Fatal("unexpected extra publication")
	}
}
