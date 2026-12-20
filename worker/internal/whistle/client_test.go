package whistle

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/anaregdesign/flint/core/identity"
	pb "github.com/anaregdesign/flint/worker/internal/pb/whistle/v1"
	rpc "github.com/anaregdesign/flint/worker/internal/pb/whistle/v1/whistlev1connect"
	"google.golang.org/protobuf/proto"
)

type fakeBroker struct {
	rpc.UnimplementedWhistleServiceHandler
	t        *testing.T
	expected *pb.Message
	token    string
	fail     connect.Code
	state    pb.State
}

func (b *fakeBroker) check(h http.Header) error {
	if h.Get("Authorization") != "Bearer "+b.token {
		b.t.Error("wrong topic credential")
	}
	if b.fail != 0 {
		return connect.NewError(b.fail, errors.New("upstream diagnostic"))
	}
	return nil
}

func (b *fakeBroker) Publish(_ context.Context, r *connect.Request[pb.PublishRequest]) (*connect.Response[pb.PublishResponse], error) {
	if !proto.Equal(r.Msg.Message, b.expected) {
		b.t.Errorf("unstable publish %v", r.Msg)
	}
	if err := b.check(r.Header()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.PublishResponse{Topic: b.expected.Topic, Id: b.expected.Id, PublicationId: "pub1"}), nil
}
func (b *fakeBroker) LookupPublish(_ context.Context, r *connect.Request[pb.LookupPublishRequest]) (*connect.Response[pb.PublishResponse], error) {
	if r.Msg.Topic != b.expected.Topic || r.Msg.Id != b.expected.Id {
		b.t.Error("wrong producer lookup")
	}
	if err := b.check(r.Header()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.PublishResponse{Topic: b.expected.Topic, Id: b.expected.Id, PublicationId: "pub1", Duplicate: true}), nil
}
func (b *fakeBroker) GetEvent(_ context.Context, r *connect.Request[pb.GetEventRequest]) (*connect.Response[pb.GetEventResponse], error) {
	if r.Msg.GetPublicationId() != "pub1" {
		b.t.Error("wrong publication lookup")
	}
	if err := b.check(r.Header()); err != nil {
		return nil, err
	}
	m := b.expected
	return connect.NewResponse(&pb.GetEventResponse{Topic: m.Topic, Id: m.Id, PublicationId: "pub1", NotBefore: m.NotBefore, ExpiresAt: m.ExpiresAt,
		Subscriptions: []*pb.SubscriptionStatus{{Subscription: m.Topic + ".worker", State: b.state}}}), nil
}

func (b *fakeBroker) start() *Client {
	_, handler := rpc.NewWhistleServiceHandler(b)
	server := httptest.NewServer(handler)
	b.t.Cleanup(server.Close)
	return client(server.URL)
}

func TestPublishLookupStatus(t *testing.T) {
	ref := job("event")
	m, err := client("").message(ref)
	if err != nil {
		t.Fatal(err)
	}
	c := (&fakeBroker{t: t, expected: m, token: "events-publish"}).start()
	ctx := t.Context()
	for range 2 {
		if id, err := c.Publish(ctx, ref); id != "pub1" || err != nil {
			t.Fatalf("publish %s %v", id, err)
		}
	}
	if id, err := c.Lookup(ctx, ref); id != "pub1" || err != nil {
		t.Fatalf("lookup %s %v", id, err)
	}
	for state, want := range map[pb.State]identity.DeliveryStatus{
		pb.State_STATE_AWAITING_RELAY: identity.DeliveryPending,
		pb.State_STATE_SCHEDULED:      identity.DeliveryPending,
		pb.State_STATE_READY:          identity.DeliveryPending,
		pb.State_STATE_ACTIVE:         identity.DeliveryPending,
		pb.State_STATE_RETRY_WAITING:  identity.DeliveryPending,
		pb.State_STATE_REDRIVE_QUEUED: identity.DeliveryPending,
		pb.State_STATE_ACKNOWLEDGED:   identity.DeliveryDone,
		pb.State_STATE_DEAD_LETTERED:  identity.DeliveryDead,
		pb.State_STATE_TTL_EXPIRED:    identity.DeliveryGone,
		pb.State_STATE_EXPIRED:        identity.DeliveryGone,
		pb.State_STATE_CANCELED:       identity.DeliveryGone,
		pb.State_STATE_DISCARDED:      identity.DeliveryGone,
	} {
		t.Run(state.String(), func(t *testing.T) {
			c := (&fakeBroker{t: t, expected: m, token: "events-publish", state: state}).start()
			if got, err := c.Status(ctx, ref, "pub1"); got != want || err != nil {
				t.Fatalf("status %v, %v", got, err)
			}
		})
	}
}

func TestRejectUnknownPublication(t *testing.T) {
	ref := job("event")
	m, _ := client("").message(ref)
	broker := func(code connect.Code) *Client {
		return (&fakeBroker{t: t, expected: m, token: "events-publish", fail: code, state: pb.State_STATE_ACKNOWLEDGED}).start()
	}
	ctx := t.Context()
	if _, err := broker(connect.CodeAlreadyExists).Publish(ctx, ref); err != identity.ErrInvalid {
		t.Fatalf("conflict %v", err)
	}
	missing := broker(connect.CodeNotFound)
	if id, err := missing.Lookup(ctx, ref); id != "" || err != nil {
		t.Fatalf("missing %s %v", id, err)
	}
	if got, err := missing.Status(ctx, ref, "pub1"); got != identity.DeliveryGone || err != nil {
		t.Fatal("missing event")
	}
	unavailable := broker(connect.CodeUnavailable)
	if _, err := unavailable.Lookup(ctx, ref); err != identity.ErrUnavailable {
		t.Fatal("uncertain admission treated as absent")
	}
	if _, err := unavailable.Status(ctx, ref, "pub1"); err != identity.ErrUnavailable {
		t.Fatal("uncertain state treated as absent")
	}
	ref.Generation++
	if _, err := broker(0).Status(ctx, ref, "pub1"); err != identity.ErrInvalid {
		t.Fatal("mismatched event")
	}
}

func TestReconciliationCheckpointHints(t *testing.T) {
	tick := &pb.Message{Topic: "flint.reconcile", Id: "whistle.tick.v1/2/1700000000", Type: "whistle.tick.v1", Source: "whistle", ContentType: "application/json", Data: []byte(`{"interval_seconds":2,"slot_start_ms":1700000000000}`)}
	local := client("")
	next := local.continuation(hint{Scope: local.scope, Parent: identity.Digest([]byte("pub1"))})
	for _, code := range []connect.Code{0, connect.CodeUnavailable} {
		c := (&fakeBroker{t: t, expected: next, token: "reconcile-publish", fail: code}).start()
		f := &fakeRunner{more: true}
		h := c.Handler(f, nil)
		for range 2 {
			serve(t, h, request(t, reconcile, envelope(tick)), 204)
		}
		f.more = false
		serve(t, h, request(t, reconcile, envelope(next)), 204)
		f.err = identity.ErrUnavailable
		serve(t, h, request(t, reconcile, envelope(tick)), 503)
		if f.scans != 4 || f.jobs != 0 {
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
	next.Id = "forged"
	serve(t, h, request(t, reconcile, envelope(next)), 400)
}
