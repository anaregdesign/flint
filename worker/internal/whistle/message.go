// Package whistle adapts the pinned Whistle wire contract to Flint jobs.
// All business decisions use the current guarded records in Flashlight.
package whistle

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/whistle/sdks/go"
	"google.golang.org/protobuf/proto"
)

const reconcile = "reconcile"

func topic(name string) string        { return "flint." + name }
func subscription(name string) string { return topic(name) + ".worker" }

type codec struct {
	key            []byte
	history, scope string
}

// Length-prefix every input. Derive independent names for history scope,
// continuation hints and immutable jobs without sending issuer secrets.
func digest(key []byte, domain string, parts ...string) string {
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "flint.worker.%s.v2/", domain)
	for _, part := range parts {
		fmt.Fprintf(mac, "%d:%s", len(part), part)
	}
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func newCodec(key []byte, issuer, history string) codec {
	return codec{key: key, history: history, scope: digest(key, "scope", issuer, history)}
}

type reference struct {
	Key   string `json:"key"`
	Scope string `json:"scope"`
	Step  uint64 `json:"step,omitempty"`
}

func opaque(s string) bool {
	if len(s) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32
}

// The job key selects a closed set of routes. Only fan-out and deletion
// work may introduce a new step. The topic binds the mail class to the ID.
func (r reference) route(authMail bool) string {
	kind, suffix, _ := strings.Cut(r.Key, "-")
	if !opaque(suffix) || !opaque(r.Scope) || authMail && kind != "mail" {
		return ""
	}
	switch kind {
	case "mail":
		if r.Step != 0 {
			return ""
		}
		if authMail {
			return "mail.auth"
		}
		return "mail.notification"
	case "event":
		return "events"
	case "purge", "termspurge":
		return "purge"
	}
	return ""
}

func (c codec) job(r reference, authMail bool, due, end int64) (*sdk.Message, error) {
	name := r.route(authMail)
	if name == "" || due <= 0 || name == "purge" && end != 0 || name != "purge" && end <= due {
		return nil, identity.ErrInvalid
	}
	data, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	id := digest(c.key, "job", topic(name), string(data), fmt.Sprint(due), fmt.Sprint(end))
	return &sdk.Message{
		Topic: topic(name), Id: "job-" + id, Source: "flint", Type: "flint.job.v2",
		Data: data, ContentType: "application/json", NotBefore: due, ExpiresAt: end,
	}, nil
}

func (c codec) message(ref identity.JobRef) (*sdk.Message, error) {
	if ref.History != c.history || ref.DueAt.IsZero() {
		return nil, identity.ErrInvalid
	}
	first := ref.DueAt.Truncate(time.Millisecond)
	if first.Before(ref.DueAt) {
		first = first.Add(time.Millisecond)
	}
	var end int64
	if !ref.Deadline.IsZero() {
		end = ref.Deadline.UnixMilli()
		if end <= 0 { // A real deadline must never become the no-expiry sentinel.
			return nil, identity.ErrInvalid
		}
	}
	return c.job(reference{Key: ref.Key, Scope: c.scope, Step: ref.Step}, ref.AuthMail, first.UnixMilli(), end)
}

// The full canonical message binds every field, including the window.
// Old signed scopes are safe no-ops. An arbitrary key never reaches storage.
func (c codec) parseJob(m *sdk.Message) (identity.JobRef, bool, error) {
	var r reference
	if json.Unmarshal(m.Data, &r) != nil {
		return identity.JobRef{}, false, identity.ErrInvalid
	}
	authMail := m.Topic == topic("mail.auth")
	expected, err := c.job(r, authMail, m.NotBefore, m.ExpiresAt)
	if err != nil || !proto.Equal(m, expected) {
		return identity.JobRef{}, false, identity.ErrInvalid
	}
	if r.Scope != c.scope {
		return identity.JobRef{}, false, nil
	}
	ref := identity.JobRef{Key: r.Key, History: c.history, Step: r.Step, AuthMail: authMail, DueAt: time.UnixMilli(m.NotBefore).UTC()}
	if m.ExpiresAt != 0 {
		ref.Deadline = time.UnixMilli(m.ExpiresAt).UTC()
	}
	return ref, true, nil
}

type hint struct {
	Scope  string `json:"scope"`
	Parent string `json:"parent"`
}

func (c codec) continuation(h hint) *sdk.Message {
	data, _ := json.Marshal(h)
	return &sdk.Message{
		Topic: topic(reconcile), Id: "next-" + digest(c.key, "next", topic(reconcile), string(data)),
		Type: "flint.continue.v2", Source: "flint", ContentType: "application/json", Data: data,
	}
}

const assignmentPrefix = "whistle.tick.v1/assignment/"

type assignment struct {
	Epoch uint64 `json:"assignment_epoch"`
}

type tick struct {
	Interval int64 `json:"interval_seconds"`
	Start    int64 `json:"slot_start_ms"`
}

// A tick is a wake-up only. The cutoff and cursor come from Core.
func (c codec) wake(m *sdk.Message) (bool, error) {
	if m.Type == "flint.continue.v2" {
		var h hint
		if json.Unmarshal(m.Data, &h) != nil || !opaque(h.Scope) || !opaque(h.Parent) || !proto.Equal(m, c.continuation(h)) {
			return false, identity.ErrInvalid
		}
		return h.Scope == c.scope, nil
	}
	if strings.HasPrefix(m.Id, assignmentPrefix) {
		var a assignment
		if json.Unmarshal(m.Data, &a) != nil || a.Epoch == 0 {
			return false, identity.ErrInvalid
		}
		data, _ := json.Marshal(a)
		expected := &sdk.Message{
			Topic: topic(reconcile), Id: fmt.Sprintf("%s%d", assignmentPrefix, a.Epoch),
			Type: "whistle.tick.v1", Source: "whistle", ContentType: "application/json", Data: data,
		}
		if !proto.Equal(m, expected) {
			return false, identity.ErrInvalid
		}
		return true, nil
	}
	var t tick
	if json.Unmarshal(m.Data, &t) != nil || t.Interval < 1 || t.Interval > 86400 || t.Start < 0 || t.Start%(1000*t.Interval) != 0 {
		return false, identity.ErrInvalid
	}
	data, _ := json.Marshal(t)
	expected := &sdk.Message{
		Topic: topic(reconcile), Id: fmt.Sprintf("whistle.tick.v1/%d/%d", t.Interval, t.Start/1000),
		Type: "whistle.tick.v1", Source: "whistle", ContentType: "application/json", Data: data,
	}
	if !proto.Equal(m, expected) {
		return false, identity.ErrInvalid
	}
	if time.Now().UnixMilli() < t.Start {
		return false, identity.ErrUnavailable
	}
	return true, nil
}
