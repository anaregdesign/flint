package flashlightstore

import (
	"context"
	"errors"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/anaregdesign/flashlight/pb/flashlight/v1"
	pbconnect "github.com/anaregdesign/flashlight/pb/flashlight/v1/flashlightv1connect"
	"github.com/anaregdesign/flashlight/sdks/go"
	"github.com/anaregdesign/flint/core/identity"
)

// Only this test implements a DocumentService. Use the generated handler and
// request types to check the namespace received on the wire and return an
// authentic NOT_FOUND response after a replica loses its registration.
type unregistered struct {
	pbconnect.UnimplementedDocumentServiceHandler
	reads, writes atomic.Int32
}

func (s *unregistered) BatchGet(_ context.Context, req *connect.Request[pb.BatchGetRequest]) (*connect.Response[pb.BatchGetResponse], error) {
	if req.Msg.Namespace == "issuer-test" {
		s.reads.Add(1)
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("unknown namespace"))
}

func (s *unregistered) Apply(_ context.Context, req *connect.Request[pb.ApplyRequest]) (*connect.Response[pb.ApplyResponse], error) {
	if req.Msg.Namespace == "issuer-test" {
		s.writes.Add(1)
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("unknown namespace"))
}

func TestLostNamespaceIsNotAMissingDocument(t *testing.T) {
	service := new(unregistered)
	_, handler := pbconnect.NewDocumentServiceHandler(service)
	server := httptest.NewServer(handler)
	defer server.Close()
	db := &Store{namespace: sdk.NewClient(server.Client(), server.URL).Namespace("issuer-test")}
	if _, err := db.Get(t.Context(), "deployment"); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("Get against an unregistered namespace returned %v", err)
	}
	err := db.Apply(t.Context(), []identity.Change{{Kind: "check", Key: "deployment", Version: time.Unix(1, 0)}})
	if !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("Apply against an unregistered namespace returned %v", err)
	}
	if service.writes.Load() != 1 || service.reads.Load() != 2 {
		t.Fatal("expected the initial read, a single Apply and a read-only routing check")
	}
}
