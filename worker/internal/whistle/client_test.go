package whistle

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
	pb "github.com/anaregdesign/whistle/pb/whistle/v1"
	rpc "github.com/anaregdesign/whistle/pb/whistle/v1/whistlev1connect"
	"google.golang.org/protobuf/proto"
)

type fakeBroker struct {
	rpc.UnimplementedWhistleServiceHandler
	t        *testing.T
	expected *pb.Message
	fail     connect.Code
	replyID  string
}

func (b *fakeBroker) check(h http.Header) error {
	if len(h.Values("Authorization")) != 0 {
		b.t.Error("Publish and LookupPublish must use only the mTLS identity")
	}
	if b.fail != 0 {
		return connect.NewError(b.fail, errors.New("upstream diagnostic"))
	}
	return nil
}

func (b *fakeBroker) Publish(_ context.Context, r *connect.Request[pb.PublishRequest]) (*connect.Response[pb.PublishResponse], error) {
	if r.Msg.Namespace != "flint" || !proto.Equal(r.Msg.Message, b.expected) {
		b.t.Errorf("unstable publish %v", r.Msg)
	}
	if err := b.check(r.Header()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.PublishResponse{Topic: b.expected.Topic, Id: b.expected.Id, PublicationId: "pub1"}), nil
}
func (b *fakeBroker) LookupPublish(_ context.Context, r *connect.Request[pb.LookupPublishRequest]) (*connect.Response[pb.PublishResponse], error) {
	if r.Msg.Namespace != "flint" || r.Msg.Topic != b.expected.Topic || r.Msg.Id != b.expected.Id {
		b.t.Error("wrong producer lookup")
	}
	if err := b.check(r.Header()); err != nil {
		return nil, err
	}
	id := b.expected.Id
	if b.replyID != "" {
		id = b.replyID
	}
	return connect.NewResponse(&pb.PublishResponse{Topic: b.expected.Topic, Id: id, PublicationId: "pub1", Duplicate: true}), nil
}

func (b *fakeBroker) start() *Client {
	_, handler := rpc.NewWhistleServiceHandler(b)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.Version != tls.VersionTLS13 || len(r.TLS.PeerCertificates) == 0 {
			b.t.Error("missing publisher mTLS")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert}
	server.StartTLS()
	b.t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	cfg := testConfig()
	cfg.URL = server.URL
	cfg.TLS = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13, Certificates: server.TLS.Certificates}
	c, err := New(cfg, make([]byte, 32), "https://issuer.example", "history-one")
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(c.Close)
	return c
}

func TestPublishLookup(t *testing.T) {
	ref := job("event")
	m, err := client().message(ref)
	if err != nil {
		t.Fatal(err)
	}
	c := (&fakeBroker{t: t, expected: m}).start()
	ctx := t.Context()
	for range 2 {
		if id, err := c.Publish(ctx, ref); id != "pub1" || err != nil {
			t.Fatalf("publish %s %v", id, err)
		}
	}
	if id, err := c.Lookup(ctx, ref); id != "pub1" || err != nil {
		t.Fatalf("lookup %s %v", id, err)
	}
}

func TestRejectUnknownPublication(t *testing.T) {
	ref := job("event")
	m, _ := client().message(ref)
	broker := func(code connect.Code) *Client {
		return (&fakeBroker{t: t, expected: m, fail: code}).start()
	}
	ctx := t.Context()
	if _, err := broker(connect.CodeAlreadyExists).Publish(ctx, ref); err != identity.ErrInvalid {
		t.Fatalf("conflict %v", err)
	}
	missing := broker(connect.CodeNotFound)
	if id, err := missing.Lookup(ctx, ref); id != "" || err != nil {
		t.Fatalf("missing %s %v", id, err)
	}
	unavailable := broker(connect.CodeUnavailable)
	if _, err := unavailable.Lookup(ctx, ref); err != identity.ErrUnavailable {
		t.Fatal("uncertain admission treated as absent")
	}
}

func TestReconciliationCheckpointHints(t *testing.T) {
	tick := &pb.Message{Topic: "flint.reconcile", Id: "whistle.tick.v1/2/1700000000", Type: "whistle.tick.v1", Source: "whistle", ContentType: "application/json", Data: []byte(`{"interval_seconds":2,"slot_start_ms":1700000000000}`)}
	local := client()
	next := local.continuation(hint{Scope: local.scope, Parent: identity.Digest([]byte("pub1"))})
	for _, code := range []connect.Code{0, connect.CodeUnavailable} {
		c := (&fakeBroker{t: t, expected: next, fail: code}).start()
		f := &fakeRunner{more: true}
		h := c.Handler(f, nil)
		for range 2 {
			serve(t, h, request(t, reconcile, envelope(tick)), 204)
		}
		f.more = false
		serve(t, h, request(t, reconcile, envelope(next)), 204)
		f.err = identity.ErrUnavailable
		serve(t, h, request(t, reconcile, envelope(tick)), 503)
		if f.scans != 4 || f.jobs != 0 || f.fresh != 0 {
			t.Fatal("reconcile never runs jobs directly")
		}
	}
	h := local.Handler(nil, nil)
	for _, edit := range []func(*pb.Message){
		func(m *pb.Message) { m.Id = "other" },
		func(m *pb.Message) { m.Source = "other" },
		func(m *pb.Message) { m.Type = "flint.job.v1" },
		func(m *pb.Message) { m.Data = []byte(`{"interval_seconds":1,"slot_start_ms":0}`) },
	} {
		m := proto.CloneOf(tick)
		edit(m)
		serve(t, h, request(t, reconcile, envelope(m)), 400)
	}
	old := proto.CloneOf(next)
	old.Type = "flint.continue.v1"
	serve(t, h, request(t, reconcile, envelope(old)), 400)
	next.Id = "forged"
	serve(t, h, request(t, reconcile, envelope(next)), 400)
}

type countingSender struct{ calls int }

func (s *countingSender) Send(context.Context, identity.Message) error { s.calls++; return nil }

// A contradictory LookupPublish receipt is evidence for quarantine.
// Unavailable transport and a mismatched Push alone cannot change a binding.
func TestPushAfterAdmissionConflict(t *testing.T) {
	for _, mode := range []string{"matching", "conflicting", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
			db := teststore.New()
			s := &identity.Service{
				Store: db, DefaultDisplayName: "Example ID", History: "history-one", Issuer: "https://issuer.example", Now: func() time.Time { return now },
				PrivacyKey: []byte(identity.Random()), LinkTTL: 10 * time.Minute, ReceiptTTL: time.Hour, NotificationTTL: time.Hour,
				RateLimit: 100, RateWindow: time.Minute, SendLimit: 200, RecoveryReserve: 100,
				ClientIDsTx: func(*identity.Tx) ([]string, error) { return nil, nil },
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(s.BeginBootstrap(ctx, ""))
			must(s.InitAdminCount(ctx))
			must(s.ReconcileJobs(ctx))
			must(s.FinishBootstrap(ctx))
			must(s.RequestLink(ctx, "signup", "worker@example.test", "", ""))
			now = now.Add(time.Second)
			keys, _, err := db.DuePage(ctx, now, "", 100)
			must(err)
			var key string
			for _, k := range keys {
				if strings.HasPrefix(k, "mail-") {
					key = k
				}
			}
			_, ref, _, err := s.InspectJob(s.Begin(ctx), key)
			must(err)
			msg, err := client().message(ref)
			must(err)

			missing := (&fakeBroker{t: t, expected: msg, fail: connect.CodeUnavailable}).start()
			if _, err := s.Reconcile(ctx, missing); !errors.Is(err, identity.ErrUnavailable) {
				t.Fatal(err)
			}
			now = now.Add(time.Second)
			b := &fakeBroker{t: t, expected: msg}
			if mode == "conflicting" {
				b.replyID = "otherProducer"
			}
			if mode == "unavailable" {
				b.fail = connect.CodeUnavailable
			}
			c := b.start()
			_, err = s.Reconcile(ctx, c)
			if mode == "unavailable" {
				if !errors.Is(err, identity.ErrUnavailable) {
					t.Fatal(err)
				}
			} else {
				must(err)
			}
			before, err := db.Get(ctx, key)
			must(err)
			now = now.Add(31 * time.Second)
			sender := new(countingSender)
			h := c.Handler(s, sender)
			if mode == "matching" {
				_, err = s.Reconcile(ctx, missing)
				must(err)
				bad := envelope(msg)
				bad.PublicationId = "foreign"
				serve(t, h, request(t, "mail.auth", bad), 400)
			}
			if mode == "conflicting" {
				serve(t, h, request(t, "mail.auth", envelope(msg)), 503)
				j, _, _, err := s.InspectJob(s.Begin(ctx), key)
				must(err)
				if j.PublishState != identity.PublishQuarantined || sender.calls != 0 {
					t.Fatal("quarantine bypassed")
				}
			} else {
				serve(t, h, request(t, "mail.auth", envelope(msg)), 204)
				if sender.calls != 1 {
					t.Fatal("valid Push blocked")
				}
				return
			}
			after, err := db.Get(ctx, key)
			must(err)
			if !after.Version.Equal(before.Version) {
				t.Fatal("quarantined row mutated")
			}
		})
	}
}

func TestAssignmentTick(t *testing.T) {
	c := client()
	f := &fakeRunner{}
	h := c.Handler(f, nil)
	m := &pb.Message{Topic: "flint.reconcile", Id: "whistle.tick.v1/assignment/7", Type: "whistle.tick.v1", Source: "whistle", ContentType: "application/json", Data: []byte(`{"assignment_epoch":7}`)}
	for range 2 {
		serve(t, h, request(t, reconcile, envelope(m)), 204)
	}
	for _, edit := range []func(*pb.Message){
		func(m *pb.Message) { m.Source = "flint" },
		func(m *pb.Message) { m.Id = "whistle.tick.v1/assignment/07" },
		func(m *pb.Message) { m.Data = []byte(`{"assignment_epoch":8}`) },
		func(m *pb.Message) { m.Id = "whistle.tick.v1/assignment/0"; m.Data = []byte(`{"assignment_epoch":0}`) },
		func(m *pb.Message) { m.Data = []byte(`{"assignment_epoch":7,"key":"x"}`) },
		func(m *pb.Message) { m.Data = []byte(`{"assignment_epoch":18446744073709551616}`) },
	} {
		invalid := proto.CloneOf(m)
		edit(invalid)
		serve(t, h, request(t, reconcile, envelope(invalid)), 400)
	}
	f.err = identity.ErrUnavailable
	serve(t, h, request(t, reconcile, envelope(m)), 503)
	if f.scans != 3 || f.jobs != 0 || f.fresh != 3 {
		t.Fatal("invalid tick changed scan state")
	}
}
