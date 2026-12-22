// Package whistle accepts authenticated command deliveries. It has no
// broker publishing or outbound credential.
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

	"github.com/anaregdesign/flint/core/commandwire"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/worker/internal/config"
	"github.com/anaregdesign/whistle/sdks/go"
	"google.golang.org/protobuf/proto"
)

type runner interface {
	RunCommand(context.Context, identity.Command, identity.CommandDelivery, identity.Sender) (uint64, bool, error)
}

type handler struct {
	config  config.Whistle
	codec   *commandwire.Codec
	service runner
	sender  identity.Sender
}

func New(c config.Whistle, key []byte, issuer, history string, service runner, sender identity.Sender) (http.Handler, error) {
	codec, err := commandwire.New(key, issuer, history, c.Namespace)
	if err != nil {
		return nil, err
	}
	return &handler{c, codec, service, sender}, nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	name, ok := strings.CutPrefix(r.URL.EscapedPath(), "/push/")
	cred, found := h.config.Routes[name]
	if !ok || !found || r.URL.RawQuery != "" || r.URL.ForceQuery {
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
	// Every command subscription must support Continue, even if this
	// particular command can finish in one invocation.
	progress, err := sdk.PushProgress(r.Header)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	d, err := sdk.DecodePush(r.Body)
	topic := "flint." + name
	if err != nil || d.Namespace != h.config.Namespace || d.Subscription != topic+".worker" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	m := d.Message
	if !proto.Equal(m, &sdk.Message{Topic: topic, Id: m.Id, Data: m.Data, Source: "flint", Type: "flint.command.v1", ContentType: "application/octet-stream"}) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	command, err := h.codec.Open(name, m.Id, m.Data)
	if err != nil {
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
	var checkpoint uint64
	if ctx.Err() == nil && available > 0 {
		delivery := identity.CommandDelivery{PublicationID: d.PublicationId, DeliveryID: d.DeliveryId, Progress: progress,
			DeliveryPosition: identity.DeliveryPosition{Cycle: d.Cycle, Attempt: d.Attempt}}
		var complete bool
		checkpoint, complete, err = h.service.RunCommand(ctx, command, delivery, h.sender)
		switch {
		case errors.Is(err, identity.ErrInvalid):
			status = http.StatusBadRequest
		case err == nil && ctx.Err() == nil && time.Now().Before(end):
			if complete && checkpoint >= progress {
				status = http.StatusNoContent
			} else if !complete && checkpoint > progress {
				status = http.StatusConflict
			}
		}
	}
	if status == http.StatusConflict {
		if err := sdk.ContinuePush(w, checkpoint); err != nil {
			status = http.StatusInternalServerError
		}
	} else {
		w.WriteHeader(status)
	}
	log.Printf("worker push route=%s status=%d elapsed_ms=%d available_ms=%d remaining_ms=%d", name, status, time.Since(start).Milliseconds(), available.Milliseconds(), time.Until(end).Milliseconds())
}
