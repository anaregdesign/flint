package whistle

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/anaregdesign/flint/worker/internal/pb/whistle/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func envelope(m *pb.Message) *pb.Delivery {
	now := time.Now()
	return &pb.Delivery{
		Message: m, Subscription: m.Topic + ".worker", PublicationId: "pub1", DeliveryId: "delivery1",
		Origin: &pb.Origin{EventId: make([]byte, 32), Partition: 1, Offset: 12}, TransportEventId: make([]byte, 32),
		Partition: 1, Offset: 12, Lane: pb.Lane_LANE_NORMAL, Attempt: 1,
		Deadline: now.Add(30 * time.Second).UnixMilli(), PushDeadline: now.Add(15 * time.Second).UnixMilli(),
	}
}

func redrive(d *pb.Delivery) {
	d.Cycle, d.Lane, d.Attempt = 1, pb.Lane_LANE_REDRIVE, 32
	d.TransportEventId[0] = 1
	d.Offset++
}

func wire(t *testing.T, d *pb.Delivery) []byte {
	t.Helper()
	body, err := protojson.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func decodeCases(t *testing.T, check func(*testing.T, []byte, bool)) {
	msg := &pb.Message{Topic: "flint.mail.auth", Id: "test", Data: []byte("ok")}
	d := envelope(msg)
	raw := wire(t, d)
	t.Run("normal", func(t *testing.T) { check(t, raw, true) })
	redrive(d)
	t.Run("redrive", func(t *testing.T) { check(t, wire(t, d), true) })
	t.Run("exact size", func(t *testing.T) { check(t, append(raw, bytes.Repeat([]byte(" "), maxBytes-len(raw))...), true) })
	t.Run("over size", func(t *testing.T) { check(t, append(raw, bytes.Repeat([]byte(" "), maxBytes-len(raw)+1)...), false) })
	t.Run("unknown", func(t *testing.T) { check(t, append([]byte("{\"ackToken\":\"x\","), raw[1:]...), false) })
	t.Run("duplicate", func(t *testing.T) { check(t, append([]byte("{\"attempt\":1,"), raw[1:]...), false) })
	for name, change := range map[string]func(*pb.Delivery){
		"missing message":  func(d *pb.Delivery) { d.Message = nil },
		"invalid id":       func(d *pb.Delivery) { d.Message.Id = ".test" },
		"empty data":       func(d *pb.Delivery) { d.Message.Data = nil },
		"data limit":       func(d *pb.Delivery) { d.Message.Data = make([]byte, (256<<10)+1) },
		"metadata limit":   func(d *pb.Delivery) { d.Message.Source = strings.Repeat("x", 16<<10) },
		"subscription":     func(d *pb.Delivery) { d.Subscription = "a b" },
		"publication":      func(d *pb.Delivery) { d.PublicationId = "a b" },
		"delivery":         func(d *pb.Delivery) { d.DeliveryId = "" },
		"partition":        func(d *pb.Delivery) { d.Origin.Partition, d.Partition = 256, 256 },
		"origin":           func(d *pb.Delivery) { d.Origin = nil },
		"offset":           func(d *pb.Delivery) { d.Offset++ },
		"ids":              func(d *pb.Delivery) { d.TransportEventId[3]++ },
		"lane":             func(d *pb.Delivery) { d.Lane = 4 },
		"redrive origin":   func(d *pb.Delivery) { redrive(d); d.TransportEventId = d.Origin.EventId },
		"redrive cycle":    func(d *pb.Delivery) { redrive(d); d.Cycle = 0 },
		"attempt":          func(d *pb.Delivery) { d.Attempt = 33 },
		"zero attempt":     func(d *pb.Delivery) { d.Attempt = 0 },
		"expired":          func(d *pb.Delivery) { d.Message.ExpiresAt = d.Deadline - 1 },
		"before release":   func(d *pb.Delivery) { d.Message.NotBefore = d.PushDeadline },
		"negative release": func(d *pb.Delivery) { d.Message.NotBefore = -1 },
		"past lease":       func(d *pb.Delivery) { d.PushDeadline = d.Deadline + 1 },
		"pull":             func(d *pb.Delivery) { d.PushDeadline = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			d := envelope(proto.CloneOf(msg))
			change(d)
			check(t, wire(t, d), false)
		})
	}
}

func TestDecodePush(t *testing.T) {
	if _, err := decodePush(nil); err == nil {
		t.Fatal("accepted nil")
	}
	decodeCases(t, func(t *testing.T, raw []byte, valid bool) {
		if _, err := decodePush(bytes.NewReader(raw)); (err == nil) != valid {
			t.Fatalf("expected valid=%v, got %v", valid, err)
		}
	})
}

// A separate process avoids loading duplicate Protobuf descriptors or
// introducing the broker's storage graph into the Worker module.
func TestSDKParity(t *testing.T) {
	dir := os.Getenv("WHISTLE_SDK_DIR")
	if dir == "" {
		t.Skip("run ./check-sdk.sh against the pinned release")
	}
	src, err := filepath.Abs("testdata/sdkprobe.go")
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(t.TempDir(), "sdkprobe")
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-o", probe, src)
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	decodeCases(t, func(t *testing.T, raw []byte, valid bool) {
		cmd := exec.CommandContext(t.Context(), probe)
		cmd.Stdin = bytes.NewReader(raw)
		want, err := cmd.Output()
		var rejected *exec.ExitError
		if err != nil && (!errors.As(err, &rejected) || rejected.ExitCode() != 1) {
			t.Fatal(err)
		}
		got, localErr := decodePush(bytes.NewReader(raw))
		if (err == nil) != valid || (localErr == nil) != valid {
			t.Fatalf("valid=%v sdk=%v worker=%v", valid, err, localErr)
		}
		if valid {
			body, err := proto.MarshalOptions{Deterministic: true}.Marshal(got)
			if err != nil || !bytes.Equal(body, want) {
				t.Fatal("delivery differs from SDK")
			}
		}
	})
}
