package identity

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"time"
)

// EffectProgress is part of one guarded Operation. The digest binds the
// ordered plan in Whistle, so only indexes and cursors need to survive here.
// Each completed delivery or cleanup page earns one checkpoint unit.
type EffectProgress struct {
	Checkpoint  uint64
	Done        []byte         `json:",omitempty"`
	Cursors     map[int]string `json:",omitempty"`
	Next        int
	LastAttempt DeliveryPosition
	Claim       *effectClaim `json:",omitempty"`
}

type effectClaim struct {
	ExecutionClaim
	Index int
}

type commandEffect struct {
	mail    *Message
	notice  *Notice
	account string // tombstone required for either cleanup
	version string // first terms decision, empty for consent cleanup
	due     time.Time
}

// Expand each frozen subscription into separate event and logout obligations.
// The same input must always generate the same order and recipient-specific
// jti, including on Redrive. Never take a URL from the command.
func expandEffects(changes []Change, history string) ([]commandEffect, error) {
	var plan []commandEffect
	seen := make(map[string]bool)
	for _, c := range changes {
		if c.Kind != "put" || !c.Version.IsZero() || seen[c.Key] {
			return nil, ErrInvalid
		}
		seen[c.Key] = true
		var j Job
		if json.Unmarshal(c.Data, &j) != nil || j.JobHistory == "" || j.DueAt.IsZero() ||
			j != (Job{JobHistory: j.JobHistory, DueAt: j.DueAt}) ||
			history != "" && history != j.JobHistory {
			return nil, ErrInvalid
		}
		history = j.JobHistory
		switch jobKind(c.Key) {
		case "mail":
			var m Message
			if json.Unmarshal(c.Data, &m) != nil || m.History != history || m.Account == "" ||
				m.Address == "" || m.Purpose == "" || !m.Deadline.After(j.DueAt) {
				return nil, ErrInvalid
			}
			id := Key("recipient", m.Account, m.Address, m.Purpose)
			if seen[id] {
				return nil, ErrInvalid
			}
			seen[id] = true
			plan = append(plan, commandEffect{mail: &m, due: j.DueAt})
		case "event":
			var n Notice
			if json.Unmarshal(c.Data, &n) != nil || n.ID == "" || c.Key != Key("event", n.ID) ||
				n.History != history || n.Kind == "" || n.Logout || len(n.Targets) == 0 ||
				!n.At.Equal(j.DueAt) || !n.Deadline.After(j.DueAt) {
				return nil, ErrInvalid
			}
			for _, target := range n.Targets {
				id := Key("recipient", n.ID, target.Client)
				if target.Client == "" || target.Subject == "" || seen[id] ||
					target.Events == "" && !(endsSessions(n.Kind) && target.Logout != "") {
					return nil, ErrInvalid
				}
				seen[id] = true
				add := func(channel string, logout bool) {
					single := n
					single.Targets = []subscriber{target}
					single.ID, single.Logout = Key("event", id, channel), logout
					plan = append(plan, commandEffect{notice: &single, due: j.DueAt})
				}
				if target.Events != "" {
					add("event", false)
				}
				if endsSessions(n.Kind) && target.Logout != "" {
					add("logout", true)
				}
			}
		case "purge":
			var p purgeJob
			if json.Unmarshal(c.Data, &p) != nil || p.Account == "" || p.Cursor != "" || c.Key != Key("purge", p.Account) {
				return nil, ErrInvalid
			}
			plan = append(plan, commandEffect{account: p.Account, due: j.DueAt})
		case "termspurge":
			var p decisionPurge
			if json.Unmarshal(c.Data, &p) != nil || p.Account == "" || p.Version == "" || c.Key != Key("termspurge", p.Account) {
				return nil, ErrInvalid
			}
			plan = append(plan, commandEffect{account: p.Account, version: p.Version, due: j.DueAt})
		default:
			return nil, ErrInvalid
		}
	}
	return plan, nil
}

func (tx *Tx) effectOperation(key string, expected Operation, d CommandDelivery) (Operation, error) {
	var op Operation
	ok, err := tx.Get(key, &op)
	if err != nil {
		return op, err
	}
	if !ok || !op.Applied || op.Rejected || op.Digest != expected.Digest ||
		op.Publication != d.PublicationID || op.Publication != expected.Publication ||
		op.Effects.Checkpoint < d.Progress || !tx.ops[key].Expires.IsZero() {
		return op, ErrUnavailable
	}
	return op, nil
}

// Keep cursors and effects in the same Apply. Advancing Next alone on an
// unavailable recipient cannot authorize either Continue or ACK.
func (tx *Tx) saveEffect(key string, op *Operation, i int, success bool, cursor string) error {
	p := &op.Effects
	p.Next = (i + 1) % len(p.Done)
	if success {
		if p.Checkpoint == math.MaxUint64 || p.Done[i] != 0 {
			return ErrUnavailable
		}
		p.Checkpoint++
		if cursor == "" {
			delete(p.Cursors, i)
			p.Done[i] = 1
			op.Completed = !slices.Contains(p.Done, byte(0))
		} else {
			if p.Cursors == nil {
				p.Cursors = make(map[int]string)
			}
			p.Cursors[i] = cursor
		}
	}
	if err := tx.Put(key, op, time.Time{}); err != nil {
		return err
	}
	return tx.Commit()
}

// At most one confirmed unit per Push. Rotate past failed recipients and
// try other independent effects while the request budget permits. A lost
// Continue can be answered from the durable result without starting more I/O.
func (s *Service) runEffects(ctx context.Context, key string, expected Operation, changes []Change, d CommandDelivery, sender Sender) (uint64, bool, error) {
	plan, err := expandEffects(changes, s.History)
	if err != nil || len(plan) == 0 || d.Attempt == 0 || d.Attempt > 65567 || d.DeliveryID == "" ||
		d.PublicationID == "" || expected.Digest == "" {
		return 0, false, ErrInvalid
	}
	remaining := len(plan)
	for attempts := 0; attempts < 20 && remaining > 0; attempts++ {
		tx := s.Begin(ctx)
		op, err := tx.effectOperation(key, expected, d)
		if err != nil {
			return 0, false, err
		}
		p := &op.Effects
		if len(p.Done) == 0 && p.Checkpoint == 0 {
			p.Done = make([]byte, len(plan))
		}
		if len(p.Done) != len(plan) || p.Next < 0 || p.Next >= len(plan) ||
			op.Completed != !slices.Contains(p.Done, byte(0)) ||
			op.Completed && (p.Claim != nil || len(p.Cursors) != 0) {
			return 0, false, ErrUnavailable
		}
		var confirmed uint64
		for _, bit := range p.Done {
			if bit > 1 {
				return 0, false, ErrUnavailable
			}
			confirmed += uint64(bit)
		}
		for index, cursor := range p.Cursors {
			if index < 0 || index >= len(plan) || plan[index].account == "" || p.Done[index] != 0 || cursor == "" {
				return 0, false, ErrUnavailable
			}
			confirmed++
		}
		if confirmed > p.Checkpoint {
			return 0, false, ErrUnavailable
		}
		if op.Completed || p.Checkpoint > d.Progress {
			if err := tx.Commit(); err != nil {
				return 0, false, err
			}
			return p.Checkpoint, op.Completed, nil
		}
		// Only a locally resumed loop after a confirmed failure may use the
		// same attempt for another effect. No index is visited twice.
		now := s.Now()
		if p.Claim != nil && now.Before(p.Claim.Until) ||
			attempts == 0 && !d.after(p.LastAttempt) ||
			attempts > 0 && p.LastAttempt != d.DeliveryPosition {
			return 0, false, ErrUnavailable
		}
		i := p.Next
		for remaining > 0 && p.Done[i] != 0 {
			i = (i + 1) % len(plan)
			remaining--
		}
		if remaining == 0 {
			break
		}
		remaining--
		p.LastAttempt, p.Claim = d.DeliveryPosition, nil
		e := plan[i]
		if now.Before(e.due) {
			return 0, false, ErrUnavailable
		}
		if e.account != "" {
			cursor, err := e.cleanup(tx, p.Cursors[i])
			if err != nil {
				return 0, false, err
			}
			if err := tx.saveEffect(key, &op, i, true, cursor); err != nil {
				return 0, false, err
			}
			return p.Checkpoint, op.Completed, nil
		}
		send, end, err := e.prepare(tx, sender)
		if err != nil {
			return 0, false, err
		}
		if send == nil {
			// An ineligible destination cannot satisfy an obligation.
			if err := tx.saveEffect(key, &op, i, false, ""); err != nil {
				return 0, false, err
			}
			continue
		}
		until := minTime(now.Add(30*time.Second), end)
		if limit, ok := ctx.Deadline(); ok {
			until = minTime(until, now.Add(time.Until(limit)))
		}
		if until.Sub(now) < 5*time.Second {
			return 0, false, ErrUnavailable
		}
		p.Claim = &effectClaim{ExecutionClaim{d.DeliveryID, until.UTC()}, i}
		tx.Before(until)
		if err := tx.saveEffect(key, &op, i, false, ""); err != nil {
			return 0, false, err
		}
		start := s.Now()
		if start.Before(now) || until.Sub(start) <= 5*time.Second {
			return 0, false, ErrUnavailable
		}
		call, cancel := context.WithTimeout(ctx, until.Sub(start))
		if limit, _ := call.Deadline(); call.Err() != nil || time.Until(limit) <= 5*time.Second {
			cancel()
			return 0, false, ErrUnavailable
		}
		ok := send(call) == nil
		cancel()
		finished, err := s.finishEffect(ctx, key, op, d, e.mail != nil, ok, start)
		if err != nil {
			return 0, false, err
		}
		if ok {
			return finished.Effects.Checkpoint, finished.Completed, nil
		}
	}
	return 0, false, ErrUnavailable
}

// Resolve authority and transport under the guards for this exact claim.
func (e commandEffect) prepare(tx *Tx, sender Sender) (func(context.Context) error, time.Time, error) {
	s := tx.s
	if e.mail != nil {
		m := *e.mail
		ok, err := s.deliverable(tx, m)
		if err != nil || !ok || sender == nil {
			return nil, time.Time{}, err
		}
		transport, err := s.smtpTransport(tx)
		if err != nil {
			return nil, time.Time{}, err
		}
		m.Transport = &transport
		return func(ctx context.Context) error {
			err := sender.Send(ctx, m)
			if s.OnDelivery != nil {
				s.OnDelivery(err == nil)
			}
			return err
		}, m.Deadline, nil
	}
	n := *e.notice
	if s.Events == nil || !s.Now().Before(n.Deadline) {
		return nil, time.Time{}, nil
	}
	routes, err := s.Events.EventRoutes(tx)
	if err != nil {
		return nil, time.Time{}, err
	}
	target := n.Targets[0]
	route := routes[target.Client]
	uri, want := route.EventsURI, target.Events
	if n.Logout {
		uri, want = route.BackchannelLogoutURI, target.Logout
	}
	if uri == "" || routeHash(uri) != want {
		return nil, time.Time{}, nil
	}
	return func(ctx context.Context) error {
		err := s.Events.Deliver(ctx, n, uri)
		if s.OnEvent != nil {
			s.OnEvent(err == nil)
		}
		return err
	}, n.Deadline, nil
}

// Retry only a definite CAS conflict (e.g. concurrent SMTP health change).
// Never repeat the external call when the completion outcome is uncertain.
func (s *Service) finishEffect(ctx context.Context, key string, held Operation, d CommandDelivery, mail, success bool, start time.Time) (Operation, error) {
	at := s.Now().UTC()
	want := held.Effects.Claim
	for range 8 {
		tx := s.Begin(ctx)
		op, err := tx.effectOperation(key, held, d)
		if err != nil {
			return op, err
		}
		p := &op.Effects
		now := s.Now()
		if op.Completed || p.LastAttempt != d.DeliveryPosition || p.Checkpoint != held.Effects.Checkpoint ||
			p.Claim == nil || *p.Claim != *want || len(p.Done) != len(held.Effects.Done) ||
			at.Before(start) || now.Before(at) || !now.Before(want.Until) {
			return op, ErrUnavailable
		}
		tx.Before(want.Until)
		if mail {
			if err := s.observeSMTP(tx, at, success); err != nil {
				return op, err
			}
		}
		p.Claim = nil
		err = tx.saveEffect(key, &op, want.Index, success, "")
		if !errors.Is(err, ErrConflict) {
			return op, err
		}
	}
	return Operation{}, ErrConflict
}

// A page boundary is recoverable only with its tombstone and deletions.
// Consent keys follow the monotonic registration directory; terms follow
// the immutable prior-version chain captured at account deletion.
func (e commandEffect) cleanup(tx *Tx, cursor string) (string, error) {
	if err := tx.requireTombstone(e.account); err != nil {
		return "", err
	}
	if e.version != "" {
		if cursor == "" {
			cursor = e.version
		}
		for n := 0; n < 20 && cursor != ""; n++ {
			key := Key("decision", e.account, cursor)
			var entry Acceptance
			found, err := tx.Get(key, &entry)
			if err != nil {
				return "", err
			}
			if !found || entry.Version != cursor {
				return "", ErrUnavailable
			}
			if err := tx.Delete(key); err != nil {
				return "", err
			}
			cursor = entry.Previous
		}
		return cursor, nil
	}
	clients, err := tx.clientIDs()
	if err != nil {
		return "", err
	}
	ids := slices.Clone(clients)
	slices.Sort(ids)
	n := 0
	for _, id := range ids {
		if id <= cursor {
			continue
		}
		if n == 20 {
			return cursor, nil
		}
		key := Key("consent", e.account, id)
		found, err := tx.Get(key, nil)
		if err != nil {
			return "", err
		}
		if found {
			if err := tx.Delete(key); err != nil {
				return "", err
			}
		}
		cursor = id
		n++
	}
	return "", nil
}
