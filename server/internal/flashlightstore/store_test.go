package flashlightstore

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/anaregdesign/flashlight/pb/flashlight/v1"
	pbconnect "github.com/anaregdesign/flashlight/pb/flashlight/v1/flashlightv1connect"
	"github.com/anaregdesign/flashlight/sdk"
	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestDocumentRoundTrip(t *testing.T) {
	version := time.UnixMicro(1234)
	raw := []byte{0, 1, 255}
	for _, expiry := range []time.Time{{}, time.Unix(12, 987654321)} {
		body, err := encode(identity.Change{Data: raw, Expires: expiry})
		if err != nil {
			t.Fatal(err)
		}
		_, indexed := body.Fields["expiry_ms"]
		if indexed == expiry.IsZero() {
			t.Fatal("wrong expiry index membership")
		}
		got, err := decode(sdk.Document{Fields: body.Fields, UpdateTime: version})
		if err != nil || !bytes.Equal(got.Data, raw) || !got.Expires.Equal(expiry) || !got.Version.Equal(version) {
			t.Fatalf("round trip = %+v, %v", got, err)
		}
	}
}

func TestMalformedDocumentsFailClosed(t *testing.T) {
	for _, corrupt := range []func(*sdk.Document){
		func(d *sdk.Document) { d.UpdateTime = time.Time{} },
		func(d *sdk.Document) { delete(d.Fields, "data") },
		func(d *sdk.Document) { d.Fields["data"] = &pb.Value{Kind: &pb.Value_StringValue{StringValue: "!"}} },
		func(d *sdk.Document) { delete(d.Fields, "expires") },
		func(d *sdk.Document) { delete(d.Fields, "expiry_ms") },
		func(d *sdk.Document) {
			d.Fields["expiry_ms"] = &pb.Value{Kind: &pb.Value_IntegerValue{IntegerValue: 0}}
		},
		func(d *sdk.Document) { d.Fields["expiry_ms"] = d.Fields["data"] },
	} {
		body, err := encode(identity.Change{Data: []byte("ok"), Expires: time.Unix(1234, 0)})
		if err != nil {
			t.Fatal(err)
		}
		doc := sdk.Document{Fields: body.Fields, UpdateTime: time.UnixMicro(10)}
		corrupt(&doc)
		if _, err := decode(doc); !errors.Is(err, identity.ErrUnavailable) {
			t.Fatalf("decode accepted malformed record: %v", err)
		}
	}
}

func TestApplyRejectsInvalidBatchBeforeSending(t *testing.T) {
	s := &Store{} // Any attempt to issue an RPC fails the test.
	put := identity.Change{Key: "id", Kind: "put", Data: []byte("x")}
	for _, batch := range [][]identity.Change{
		nil, {put, put}, make([]identity.Change, 33),
		{{Kind: "put", Key: "a/b"}}, {{Kind: "check", Key: strings.Repeat("a", 257)}},
		{{Kind: "unknown", Key: "x"}}, {{Kind: "delete", Key: "x"}},
		{{Kind: "check", Key: "x", Version: time.Unix(0, 1)}},
		{{Kind: "put", Key: "x", Data: make([]byte, maxBody*3/4)}},
		{{Kind: "put", Key: "x", Data: make([]byte, maxBody)}},
	} {
		if err := s.Apply(t.Context(), batch); !errors.Is(err, identity.ErrInvalid) {
			t.Fatalf("invalid batch returned %v", err)
		}
	}
}

func TestApplyErrorsDistinguishWireConflictsFromUncertainCommits(t *testing.T) {
	failure := errors.New("sensitive detail")
	detail, err := connect.NewErrorDetail(&pb.CommitOutcomeUnknown{})
	if err != nil {
		t.Fatal(err)
	}
	ambiguous := connect.NewWireError(connect.CodeAborted, failure)
	ambiguous.AddDetail(detail)
	for _, tc := range []struct{ input, want error }{
		{nil, nil},
		{connect.NewWireError(connect.CodeAlreadyExists, failure), identity.ErrConflict},
		{connect.NewWireError(connect.CodeNotFound, failure), identity.ErrConflict},
		{connect.NewWireError(connect.CodeAborted, failure), identity.ErrConflict},
		{connect.NewError(connect.CodeAborted, failure), identity.ErrUnknown},
		{ambiguous, identity.ErrUnknown},
		{context.DeadlineExceeded, identity.ErrUnknown},
		{connect.NewWireError(connect.CodeUnavailable, failure), identity.ErrUnknown},
		{connect.NewWireError(connect.CodeInvalidArgument, failure), identity.ErrInvalid},
		{connect.NewWireError(connect.CodeResourceExhausted, failure), identity.ErrUnavailable},
	} {
		if got := applyError(tc.input); got != tc.want {
			t.Errorf("applyError(%v) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestOpenRejectsInvalidSettingsWithoutEchoingValues(t *testing.T) {
	if _, err := Open(t.Context(), "https://server", "", "", "", ""); err == nil {
		t.Fatal("missing database accepted")
	}
	for _, endpoint := range []string{
		"http://private", "https://private@server", "https://server/private",
		"https://server?private", "https://server#private", "https://server",
	} {
		if _, err := Open(t.Context(), endpoint, "db", "private", "private", "private"); err == nil ||
			strings.Contains(err.Error(), "private") {
			t.Errorf("unexpected configuration error: %v", err)
		}
	}
}

// Simulate a replica losing its registration after startup. There is no
// successful missing-document result in this case, only an RPC error.
type unregistered struct {
	pbconnect.UnimplementedDocumentServiceHandler
	reads, writes atomic.Int32
}

func (s *unregistered) BatchGet(_ context.Context, req *connect.Request[pb.BatchGetRequest]) (*connect.Response[pb.BatchGetResponse], error) {
	if req.Msg.Database == "issuer/test" {
		s.reads.Add(1)
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("unknown database"))
}

func (s *unregistered) Apply(_ context.Context, req *connect.Request[pb.ApplyRequest]) (*connect.Response[pb.ApplyResponse], error) {
	if req.Msg.Database == "issuer/test" {
		s.writes.Add(1)
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("unknown database"))
}

func TestLostDatabaseIsNotAMissingDocument(t *testing.T) {
	service := new(unregistered)
	_, handler := pbconnect.NewDocumentServiceHandler(service)
	server := httptest.NewServer(handler)
	defer server.Close()
	db := &Store{db: sdk.NewClient(server.Client(), server.URL).Database("issuer/test")}
	if _, err := db.Get(t.Context(), "deployment"); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("Get against an unregistered database returned %v", err)
	}
	err := db.Apply(t.Context(), []identity.Change{{Kind: "check", Key: "deployment", Version: time.Unix(1, 0)}})
	if !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("Apply against an unregistered database returned %v", err)
	}
	if service.writes.Load() != 1 || service.reads.Load() != 2 {
		t.Fatal("expected the initial read, a single Apply and a read-only routing check")
	}
}
