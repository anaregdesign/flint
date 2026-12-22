package whistle

import (
	"connectrpc.com/connect"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"github.com/anaregdesign/flint/core/identity"
	pb "github.com/anaregdesign/whistle/pb/whistle/v1"
	rpc "github.com/anaregdesign/whistle/pb/whistle/v1/whistlev1connect"
	"google.golang.org/protobuf/proto"
	"net/http/httptest"
	"testing"
	"time"
)

type broker struct {
	rpc.UnimplementedWhistleServiceHandler
	t              *testing.T
	expected       *pb.Message
	mode           string
	sends, lookups int
}

func (b *broker) Publish(_ context.Context, r *connect.Request[pb.PublishRequest]) (*connect.Response[pb.PublishResponse], error) {
	m := r.Msg.Message
	if r.Msg.Namespace != "flint" || m.Topic != "flint.events" || m.Type != "flint.command.v1" || len(r.Header().Values("Authorization")) != 0 {
		b.t.Error("unexpected publication")
	}
	if b.expected == nil {
		b.expected = m
	} else if !proto.Equal(m, b.expected) {
		b.t.Error("retried with different bytes")
	}
	b.sends++
	if b.mode == "collision" {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("collision"))
	}
	if b.sends == 1 && b.mode != "ok" {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("lost reply"))
	}
	return connect.NewResponse(&pb.PublishResponse{Topic: m.Topic, Id: m.Id, PublicationId: "published"}), nil
}
func (b *broker) LookupPublish(_ context.Context, r *connect.Request[pb.LookupPublishRequest]) (*connect.Response[pb.PublishResponse], error) {
	b.lookups++
	if r.Msg.Namespace != "flint" || r.Msg.Topic != b.expected.Topic || r.Msg.Id != b.expected.Id {
		b.t.Error("lookup identity")
	}
	switch b.mode {
	case "absent":
		return nil, connect.NewError(connect.CodeNotFound, errors.New("absent"))
	case "outage":
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("unavailable"))
	}
	return connect.NewResponse(&pb.PublishResponse{Topic: b.expected.Topic, Id: b.expected.Id, PublicationId: "existing", Duplicate: true}), nil
}
func TestPublishLookup(t *testing.T) {
	for _, tc := range []struct {
		mode           string
		sends, lookups int
		err            error
	}{{"ok", 1, 0, nil}, {"absent", 2, 1, nil}, {"outage", 1, 1, identity.ErrUnknown}, {"hit", 1, 1, identity.ErrUnknown}, {"collision", 1, 0, identity.ErrConflict}} {
		t.Run(tc.mode, func(t *testing.T) {
			b := &broker{t: t, mode: tc.mode}
			_, handler := rpc.NewWhistleServiceHandler(b)
			server := httptest.NewUnstartedServer(handler)
			server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAnyClientCert}
			server.StartTLS()
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			c, err := New(server.URL, "flint", &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13, Certificates: server.TLS.Certificates}, make([]byte, 32), "https://issuer", "one")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			cmd := identity.Command{Issuer: "https://issuer", History: "one", Issued: time.Now().UTC(), ID: identity.Key("operation", "one")}
			id, err := c.PublishCommand(t.Context(), cmd)
			if !errors.Is(err, tc.err) || b.sends != tc.sends || b.lookups != tc.lookups || (err == nil) != (id == "published") {
				t.Fatalf("%q %v sends=%d lookups=%d", id, err, b.sends, b.lookups)
			}
			if _, err := c.codec.Open("events", cmd.ID, b.expected.Data); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestResendCutoff(t *testing.T) {
	first := time.Unix(300, 123)
	end := first.Add(7*24*time.Hour - rpcBudget)
	if !resend(first, end.Add(-time.Nanosecond)) || resend(first, end) || resend(first, first.Add(-time.Nanosecond)) {
		t.Fatal("unsafe retry window")
	}
}
