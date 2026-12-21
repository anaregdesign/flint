package whistle

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	pb "github.com/anaregdesign/flint/worker/internal/pb/whistle/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var (
	resource = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$`)
	opaqueID = regexp.MustCompile(`^[!-~]{1,256}$`)
)

// Mirror Whistle v0.3.0's public Push envelope checks. check-sdk.sh
// compares this adapter with the released SDK in a separate process.
func decodePush(r io.Reader) (*pb.Delivery, error) {
	if r == nil {
		return nil, identity.ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	var d pb.Delivery
	if err != nil || len(raw) > maxBytes || protojson.Unmarshal(raw, &d) != nil {
		return nil, identity.ErrInvalid
	}
	m, o := d.Message, d.Origin
	if m == nil || !resource.MatchString(m.Id) || !resource.MatchString(m.Topic) || !resource.MatchString(d.Subscription) ||
		len(m.Data) == 0 || len(m.Data) > 256<<10 || proto.Size(m)-len(m.Data) > 16<<10 ||
		o == nil || len(o.EventId) != 32 || len(d.TransportEventId) != 32 || d.Partition >= 256 || o.Partition >= 256 ||
		!opaqueID.MatchString(d.PublicationId) || !opaqueID.MatchString(d.DeliveryId) || d.Attempt < 1 || d.Attempt > 32 ||
		m.NotBefore < 0 || d.PushDeadline <= m.NotBefore || d.Deadline < d.PushDeadline || m.ExpiresAt != 0 && m.ExpiresAt < d.Deadline {
		return nil, identity.ErrInvalid
	}
	original := bytes.Equal(o.EventId, d.TransportEventId)
	switch d.Lane {
	case pb.Lane_LANE_NORMAL:
		if !original || d.Cycle != 0 || d.Partition != o.Partition || d.Offset != o.Offset {
			return nil, identity.ErrInvalid
		}
	case pb.Lane_LANE_REDRIVE:
		if original || d.Cycle == 0 {
			return nil, identity.ErrInvalid
		}
	default:
		return nil, identity.ErrInvalid
	}
	return &d, nil
}

type runner interface {
	Reconcile(context.Context, identity.Publisher) (bool, error)
	RunJob(context.Context, identity.JobRef, identity.Sender) error
}

type handler struct {
	*Client
	service runner
	sender  identity.Sender
}

func (c *Client) Handler(service runner, sender identity.Sender) http.Handler {
	return &handler{c, service, sender}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	name, ok := strings.CutPrefix(r.URL.EscapedPath(), "/push/")
	cred, found := h.config.Routes[name]
	if !ok || !found || r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	// Ingress mode relies exclusively on authentication before the
	// request reaches the container. No forwarded header grants access.
	if !h.config.TrustedIngress && (cred.Push == "" || len(r.Header.Values("Authorization")) != 1 ||
		subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+cred.Push)) != 1) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || typ != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	d, err := decodePush(r.Body)
	if err != nil || d.Subscription != subscription(name) || d.Message.Topic != topic(name) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	end := start.Add(20 * time.Second)
	if p := time.UnixMilli(d.PushDeadline); p.Before(end) {
		end = p
	}
	if parent, ok := r.Context().Deadline(); ok && parent.Before(end) {
		end = parent
	}
	end = end.Add(-250 * time.Millisecond)
	ctx, cancel := context.WithDeadline(r.Context(), end)
	defer cancel()
	available := time.Until(end)
	status := http.StatusServiceUnavailable
	if ctx.Err() == nil && available > 0 {
		err = h.process(ctx, name, d)
		switch {
		case errors.Is(err, identity.ErrInvalid):
			status = http.StatusBadRequest
		case err == nil && ctx.Err() == nil && time.Now().Before(end):
			status = http.StatusNoContent
		}
	}
	w.WriteHeader(status)
	log.Printf("worker push route=%s status=%d elapsed_ms=%d available_ms=%d remaining_ms=%d", name, status, time.Since(start).Milliseconds(), available.Milliseconds(), time.Until(end).Milliseconds())
}

func (h *handler) process(ctx context.Context, name string, d *pb.Delivery) error {
	if name != reconcile {
		ref, current, err := h.parseJob(d.Message)
		if err != nil || !current {
			return err
		}
		if time.Now().Before(ref.DueAt) {
			return identity.ErrUnavailable
		}
		ref.PublicationID, ref.DeliveryID = d.PublicationId, d.DeliveryId
		ref.Cycle, ref.Attempt = d.Cycle, d.Attempt
		return h.service.RunJob(ctx, ref, h.sender)
	}
	current, err := h.wake(d.Message)
	if err != nil || !current {
		return err
	}
	more, err := h.service.Reconcile(ctx, h.Client)
	if err != nil || !more {
		return err
	}
	// The checkpoint is durable. Retrying this hint never replaces it.
	next := h.continuation(hint{Scope: h.scope, Parent: identity.Digest([]byte(d.PublicationId))})
	call, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := h.publish(call, next); err != nil {
		log.Print("worker continuation unconfirmed, next tick resumes checkpoint")
	}
	return nil
}
