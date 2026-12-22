// Package identity owns the rules for a single issuer and the storage contract.
package identity

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

var (
	ErrConflict     = errors.New("storage precondition failed")
	ErrUnknown      = errors.New("commit outcome unknown")
	ErrUnauthorized = errors.New("authorization required")
	// ErrLate means the batch was confirmed but the caller can no longer receive its result.
	ErrLate        = fmt.Errorf("confirmed after deadline: %w", ErrUnauthorized)
	ErrInvalid     = errors.New("invalid request")
	ErrLimited     = errors.New("request limit exceeded")
	ErrUnavailable = errors.New("service unavailable")
)

// A zero version denotes absence. Expires selects cleanup candidates only.
type Record struct {
	Data    []byte
	Version time.Time
	Expires time.Time
}
type Change struct {
	Key     string
	Version time.Time
	Kind    string
	Data    []byte
	Expires time.Time
}
type Store interface {
	Get(context.Context, string) (Record, error)
	Apply(context.Context, []Change) error
	Expired(context.Context, time.Time, int) ([]string, error)
}

func Random() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func Digest(b []byte) string {
	hash := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(hash[:])
}
func Key(kind string, parts ...string) string {
	// JSON array boundaries prevent ambiguous concatenation of opaque IDs.
	b, _ := json.Marshal(parts)
	return kind + "-" + Digest(b)
}

// Tx retains the exact version of each observed key. A commit sends one guard
// per key even for read-only decisions, which can span independent point reads.
type Tx struct {
	queued, anonymous bool
	disclosureSession string // never serialized or carried into a Worker
	s                 *Service
	ctx               context.Context
	ops               map[string]*Change
	deadline          time.Time
	done              bool
}

func (s *Service) Begin(ctx context.Context) *Tx {
	t := &Tx{s: s, ctx: ctx, ops: map[string]*Change{}}
	if !s.bound.IsZero() {
		t.ops["deployment"] = &Change{Key: "deployment", Kind: "check", Version: s.bound}
	}
	return t
}
func (t *Tx) Get(k string, dst any) (bool, error) {
	op, ok := t.ops[k]
	if !ok {
		r, err := t.s.Store.Get(t.ctx, k)
		if err != nil {
			return false, err
		}
		op = &Change{Key: k, Version: r.Version, Kind: "check", Data: r.Data, Expires: r.Expires}
		t.ops[k] = op
	}
	if op.Kind == "delete" || (op.Kind == "check" && op.Version.IsZero()) {
		return false, nil
	}
	if dst != nil {
		if err := json.Unmarshal(op.Data, dst); err != nil {
			return false, ErrUnavailable
		}
	}
	return true, nil
}
func (t *Tx) Put(k string, v any, expires time.Time) error {
	op, ok := t.ops[k]
	if !ok {
		return ErrConflict
	}
	// These records never enter HTML. Avoid expanding each &, < or > into
	// six bytes before encryption, especially in full-size translations.
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	if jobKind(k) != "" {
		t.queued = true
	}
	op.Kind = "put"
	op.Data = bytes.TrimSpace(data.Bytes())
	op.Expires = expires
	return nil
}
func (t *Tx) Create(k string, v any, expires time.Time) error {
	if op, ok := t.ops[k]; ok {
		if !op.Version.IsZero() || op.Kind != "check" {
			return ErrConflict
		}
	} else {
		t.ops[k] = &Change{Key: k, Kind: "check"}
	}
	return t.Put(k, v, expires)
}
func (t *Tx) Delete(k string) error {
	op, ok := t.ops[k]
	if !ok {
		return ErrConflict
	}
	op.Kind = "delete"
	if op.Version.IsZero() {
		op.Kind = "check"
	}
	op.Data = nil
	op.Expires = time.Time{}
	return nil
}
func (t *Tx) Handle(kind string) (string, error) {
	raw := Random()
	return raw, t.Create(Key("reserved", kind, raw), true, time.Time{})
}

// Before binds submission to the earliest relevant expiry.
func (t *Tx) Before(deadline time.Time) {
	if t.deadline.IsZero() || deadline.Before(t.deadline) {
		t.deadline = deadline
	}
}
func (t *Tx) Audit(actor, target, action string) error {
	var kind string
	switch action {
	case "delete":
		kind = "account.deleted"
	case "suspend":
		kind = "account.suspended"
	case "reinstate":
		kind = "account.reinstated"
	case "recovery":
		kind = "account.recovered"
	case "change-email":
		kind = "account.email_changed"
	case "lost-key", "revoke-all", "promote", "demote", "set-staff":
		kind = "session.revoked"
	}
	if kind != "" {
		if err := t.AccountEvent(target, kind); err != nil {
			return err
		}
	}
	return t.audit(actor, target, action, "success")
}
func (t *Tx) audit(actor, target, action, outcome string) error {
	now := t.s.Now().UTC()
	return t.Create(Key("audit", Random()), AuditEvent{actor, target, action, outcome, now}, now.Add(t.s.AuditTTL))
}

type AuditEvent struct {
	Actor, Target, Action, Outcome string
	Time                           time.Time
}

// Commit submits a transaction at most once. On the first submission only
// ErrConflict establishes a failed precondition. After an uncertain Apply,
// a mismatched receipt returns ErrUnavailable even if the change took effect.
// Calling Commit again on a closed transaction is always rejected locally.
func (t *Tx) Commit() (result error) {
	if t.done {
		return ErrConflict
	}
	t.done = true
	if handled, err := t.route(); handled {
		return err
	}
	outbox, confirmed := false, false
	defer func() {
		if result == nil && !t.deadline.IsZero() && !t.s.Now().Before(t.deadline) {
			result = ErrLate
		}
		t.s.OutboxWake.Commit(confirmed, outbox)
	}()
	if len(t.ops) == 0 {
		return nil
	}
	changes := make([]Change, 0, len(t.ops)+1)
	write := false
	for _, op := range t.ops {
		x := *op
		if x.Kind == "check" {
			x.Data = nil
			x.Expires = time.Time{}
		} else {
			write = true
			if t.s.OutboxWake != nil && x.Kind == "put" && jobKind(x.Key) != "" {
				outbox = true
			}
		}
		changes = append(changes, x)
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Key < changes[j].Key })
	var key, digest string
	if write {
		// Hash all effects and their observed dependencies. Keep bearer values out of the receipt.
		body, err := json.Marshal(changes)
		if err != nil {
			return err
		}
		key = Key("receipt", t.s.History, Random())
		digest = Digest(body)
		changes = append(changes, Change{Key: key, Kind: "put", Data: []byte(digest), Expires: t.s.Now().Add(t.s.ReceiptTTL)})
	}
	if len(changes) > 32 {
		return ErrInvalid
	}
	if !t.deadline.IsZero() && !t.s.Now().Before(t.deadline) {
		return ErrUnauthorized
	}
	err := t.s.Store.Apply(t.ctx, changes)
	if !write || !errors.Is(err, ErrUnknown) {
		confirmed = err == nil
		return err
	}
	// Never resubmit an uncertain decision. A missing receipt is inconclusive.
	stop := time.Now().Add(3 * time.Second)
	if deadline, ok := t.ctx.Deadline(); ok && deadline.Before(stop) {
		stop = deadline
	}
	ctx, cancel := context.WithDeadline(context.WithoutCancel(t.ctx), stop)
	defer cancel()
	observed, e := t.s.Store.Get(ctx, key)
	if e != nil || observed.Version.IsZero() {
		return ErrUnknown
	}
	if string(observed.Data) != digest {
		// A different receipt cannot establish that this request lost a
		// precondition race. Callers must not retry it as a new operation.
		return ErrUnavailable
	}
	confirmed = true
	return nil
}
