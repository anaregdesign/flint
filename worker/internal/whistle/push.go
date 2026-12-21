package whistle

import (
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/whistle/sdks/go"
)

type runner interface {
	ReconcileSince(context.Context, identity.Publisher, time.Time) (bool, error)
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
	if !h.config.TrustedIngress && (cred == "" || len(r.Header.Values("Authorization")) != 1 ||
		subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+cred)) != 1) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || typ != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	d, err := sdk.DecodePush(r.Body)
	if err != nil || d.Namespace != h.config.Namespace || d.Subscription != subscription(name) || d.Message.Topic != topic(name) {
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

func (h *handler) process(ctx context.Context, name string, d *sdk.Delivery) error {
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
	var since time.Time
	if strings.HasPrefix(d.Message.Id, assignmentPrefix) {
		since = time.Now()
	}
	more, err := h.service.ReconcileSince(ctx, h.Client, since)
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
