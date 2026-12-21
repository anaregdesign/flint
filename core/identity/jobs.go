package identity

import (
	"context"
	"encoding/base64"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
)

// PublishState describes admission only. Whistle owns the subsequent delivery.
type PublishState string

const (
	PublishPending     PublishState = ""
	PublishLookupOnly  PublishState = "lookup-only"
	PublishQuarantined PublishState = "quarantined"
	PublishAccepted    PublishState = "accepted"
)

// ErrRejectedDelivery identifies a definitive permanent recipient rejection.
var ErrRejectedDelivery = errors.New("delivery rejected by recipient")

var publicationID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

// DeliveryPosition is a replay fence supplied by Whistle. Only Whistle
// allocates attempts and redrive cycles. Flint never advances this value.
type DeliveryPosition struct {
	Cycle   uint64
	Attempt uint32
}

func (p DeliveryPosition) after(last DeliveryPosition) bool {
	return p.Cycle > last.Cycle || (p.Cycle == last.Cycle && p.Attempt > last.Attempt)
}

type ExecutionClaim struct {
	DeliveryID string
	Until      time.Time
}

// Job is embedded in the encrypted business document. A step identifies
// new bounded work. Delivery retries do not mutate the step or its timing.
type Job struct {
	JobHistory   string `json:"OutboxHistory"`
	Step         uint64
	DueAt        time.Time
	FirstPublish time.Time        `json:",omitzero"`
	PublishState PublishState     `json:",omitempty"`
	Publication  string           `json:",omitempty"`
	LastAttempt  DeliveryPosition `json:",omitzero"`
	Claim        *ExecutionClaim  `json:",omitempty"`
}

type JobRef struct {
	Key, History    string
	Step            uint64
	AuthMail        bool
	DueAt, Deadline time.Time
	// Only present on the authenticated delivery, never in its Message.
	PublicationID, DeliveryID string
	DeliveryPosition
}

func (s *Service) newJob(due time.Time) Job {
	return Job{JobHistory: s.History, DueAt: due.UTC()}
}

func (j *Job) advanceStep(due time.Time) error {
	if j.Step == math.MaxUint64 || due.IsZero() {
		return ErrInvalid
	}
	*j = Job{Step: j.Step + 1, JobHistory: j.JobHistory, DueAt: due.UTC()}
	return nil
}

func jobKind(key string) string {
	kind, suffix, ok := strings.Cut(key, "-")
	if !ok || len(suffix) != 43 {
		return ""
	}
	switch kind {
	case "mail", "event", "purge", "termspurge":
		if _, err := base64.RawURLEncoding.Strict().DecodeString(suffix); err == nil {
			return kind
		}
	}
	return ""
}

// Decode the business record as well as its outbox fields.
type jobRecord struct {
	*Job
	key        string
	deliveryID string
	deadline   time.Time
	body       any
}

func (tx *Tx) jobRecord(key string) (*jobRecord, error) {
	r := &jobRecord{key: key}
	switch jobKind(key) {
	case "mail":
		m := new(queuedMessage)
		r.Job, r.body = &m.Job, m
	case "event":
		n := new(Notice)
		r.Job, r.body = &n.Job, n
	case "purge":
		p := new(purgeJob)
		r.Job, r.body = &p.Job, p
	case "termspurge":
		p := new(decisionPurge)
		r.Job, r.body = &p.Job, p
	default:
		return nil, ErrInvalid
	}
	found, err := tx.Get(key, r.body)
	if err != nil || !found {
		return nil, err
	}
	switch v := r.body.(type) {
	case *queuedMessage:
		if v.Deadline.IsZero() || v.History == "" || v.Account == "" {
			return nil, ErrUnavailable
		}
		r.deadline = v.Deadline
	case *Notice:
		if v.Deadline.IsZero() || v.History == "" || v.ID == "" || key != Key("event", v.ID) {
			return nil, ErrUnavailable
		}
		r.deadline = v.Deadline
	case *purgeJob:
		if v.Account == "" || key != Key("purge", v.Account) {
			return nil, ErrUnavailable
		}
	case *decisionPurge:
		if v.Account == "" || v.Version == "" || key != Key("termspurge", v.Account) {
			return nil, ErrUnavailable
		}
	}
	// Accepted and quarantined deletion work has no expiry and is not
	// discoverable for another submission. Only its primary row is needed.
	unindexed := r.deadline.IsZero() && (r.PublishState == PublishAccepted || r.PublishState == PublishQuarantined)
	if tx.ops[key].Expires.IsZero() != unindexed {
		return nil, ErrUnavailable
	}
	return r, nil
}

func (r *jobRecord) ref() JobRef {
	m, isMail := r.body.(*queuedMessage)
	return JobRef{Key: r.key, History: r.JobHistory, Step: r.Step, AuthMail: isMail && m.Token != "", DueAt: r.DueAt, Deadline: r.deadline}
}

func (r *jobRecord) valid(history string) bool {
	if r.JobHistory != history || history == "" || !r.DueAt.After(time.Unix(0, 0)) {
		return false
	}
	if m, ok := r.body.(*queuedMessage); ok && (r.Step != 0 || m.History != history) {
		return false
	}
	if n, ok := r.body.(*Notice); ok && n.History != history {
		return false
	}
	if r.LastAttempt != (DeliveryPosition{}) && (r.PublishState != PublishAccepted || r.deadline.IsZero() ||
		r.LastAttempt.Attempt == 0 || r.LastAttempt.Attempt > 32) {
		return false
	}
	switch r.PublishState {
	case PublishPending:
		return r.Publication == "" && r.Claim == nil
	case PublishLookupOnly, PublishQuarantined:
		return !r.FirstPublish.IsZero() && r.Publication == "" && r.Claim == nil
	case PublishAccepted:
		if r.FirstPublish.IsZero() || !publicationID.MatchString(r.Publication) {
			return false
		}
		return r.Claim == nil || (r.Claim.DeliveryID != "" && r.LastAttempt.Attempt > 0 && !r.deadline.IsZero() &&
			r.Claim.Until.After(r.DueAt) && !r.Claim.Until.After(r.deadline))
	}
	return false
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (tx *Tx) removeJob(key string) error {
	if err := tx.Delete(key); err != nil {
		return err
	}
	return tx.Commit()
}

// InspectJob provides the outbox editor for a single reconciliation decision.
// The caller commits after save. An obsolete row is disposed here, including
// every fact used to establish ineligibility in the delete's guard set.
func (s *Service) InspectJob(tx *Tx, key string) (*Job, JobRef, func(time.Time) error, error) {
	if s.bound.IsZero() || s.initializing || tx.s != s {
		return nil, JobRef{}, nil, ErrUnavailable
	}
	r, err := tx.jobRecord(key)
	if err != nil || r == nil {
		return nil, JobRef{}, nil, err
	}
	if !r.valid(s.History) {
		return nil, JobRef{}, nil, ErrUnavailable
	}
	now := s.Now()
	if r.Claim == nil || !now.Before(r.Claim.Until) {
		eligible, err := s.jobEligible(tx, r, now)
		if err != nil {
			return nil, JobRef{}, nil, err
		}
		if !eligible {
			return nil, JobRef{}, nil, tx.removeJob(key)
		}
	}
	return r.Job, r.ref(), func(next time.Time) error {
		if next.IsZero() != (r.deadline.IsZero() && (r.PublishState == PublishAccepted || r.PublishState == PublishQuarantined)) || !r.valid(s.History) {
			return ErrUnavailable
		}
		return tx.Put(key, r.body, next)
	}, nil
}

func (s *Service) jobEligible(tx *Tx, r *jobRecord, now time.Time) (bool, error) {
	switch v := r.body.(type) {
	case *queuedMessage:
		return s.deliverable(tx, v.Message)
	case *Notice:
		if v.History != s.History || !now.Before(v.Deadline) || len(v.Targets) == 0 {
			return false, nil
		}
		tx.Before(v.Deadline)
		if len(v.Targets) == 1 {
			if s.Events == nil {
				return false, ErrUnavailable
			}
			routes, err := s.Events.EventRoutes(tx)
			if err != nil {
				return false, err
			}
			sub := v.Targets[0]
			route := routes[sub.Client]
			event := !v.Logout && sub.Events != "" && sub.Events == routeHash(route.EventsURI)
			logout := endsSessions(v.Kind) && sub.Logout != "" && sub.Logout == routeHash(route.BackchannelLogoutURI)
			return event || logout, nil
		}
	case *purgeJob:
		return true, tx.requireTombstone(v.Account)
	case *decisionPurge:
		return true, tx.requireTombstone(v.Account)
	}
	return true, nil
}

func (tx *Tx) requireTombstone(id string) error {
	var a Account
	found, err := tx.Get(AccountRef(id), &a)
	if err != nil {
		return err
	}
	if !found || a.ID != id || a.Status != "" {
		return ErrUnavailable
	}
	return nil
}

// Push carries the projected millisecond interval. The guarded eligibility
// check and claim always use the original full precision timestamps.
func (r *jobRecord) matches(ref JobRef) bool {
	due := r.DueAt.Truncate(time.Millisecond)
	if due.Before(r.DueAt) {
		due = due.Add(time.Millisecond)
	}
	return (ref.DueAt.Equal(due) && ref.Deadline.Equal(r.deadline.Truncate(time.Millisecond))) ||
		(ref.DueAt.Equal(r.DueAt) && ref.Deadline.Equal(r.deadline))
}

// RunJob handles one authenticated Push. A live claim is not completion
// evidence. Redelivery is the only path that can reclaim expired work.
func (s *Service) RunJob(ctx context.Context, ref JobRef, sender Sender) error {
	if s.bound.IsZero() || s.initializing {
		return ErrUnavailable
	}
	if ref.History == "" || !publicationID.MatchString(ref.PublicationID) || ref.DeliveryID == "" ||
		ref.Attempt == 0 || ref.Attempt > 32 || ref.DueAt.IsZero() || jobKind(ref.Key) == "" {
		return ErrInvalid
	}
	if ref.History != s.History {
		return nil
	}
	tx := s.Begin(ctx)
	r, err := tx.jobRecord(ref.Key)
	if err != nil || r == nil {
		return err
	}
	if !r.valid(s.History) {
		return ErrUnavailable
	}
	if ref.Step < r.Step {
		return nil
	}
	if ref.Step != r.Step || !r.matches(ref) || ref.AuthMail != r.ref().AuthMail {
		return ErrInvalid
	}
	if r.PublishState == PublishQuarantined || r.FirstPublish.IsZero() {
		return ErrUnavailable
	}
	if r.Publication != "" && ref.PublicationID != r.Publication {
		return ErrInvalid
	}
	now := s.Now()
	if r.Claim != nil && now.Before(r.Claim.Until) {
		return ErrUnavailable
	}
	if !r.deadline.IsZero() && !now.Before(r.deadline) {
		return tx.removeJob(ref.Key)
	}
	if now.Before(r.DueAt) || !ref.after(r.LastAttempt) {
		return ErrUnavailable
	}
	// The Push can win the race against the Publish response. Bind its
	// receipt in the same transaction as the claim or the split.
	r.PublishState, r.Publication = PublishAccepted, ref.PublicationID
	r.deliveryID = ref.DeliveryID
	r.LastAttempt = ref.DeliveryPosition
	switch v := r.body.(type) {
	case *queuedMessage:
		return s.sendMail(ctx, tx, r, v, sender)
	case *Notice:
		return s.dispatch(ctx, tx, r, v)
	case *purgeJob:
		return s.purge(tx, ref.Key, v)
	case *decisionPurge:
		return tx.purgeDecisions(ref.Key, v)
	}
	return ErrUnavailable
}

// Leave four seconds for completion and receipt reconciliation, plus at
// least one second for the sender. Use elapsed budgets with the service clock.
func (s *Service) deliver(ctx context.Context, tx *Tx, r *jobRecord, send func(context.Context) error) error {
	now := s.Now().UTC()
	until := minTime(now.Add(30*time.Second), r.deadline)
	if limit, ok := ctx.Deadline(); ok {
		until = minTime(until, now.Add(time.Until(limit)))
	}
	if now.Before(r.DueAt) || until.Sub(now) < 5*time.Second {
		return ErrUnavailable
	}
	r.Claim = &ExecutionClaim{DeliveryID: r.deliveryID, Until: until.UTC()}
	tx.Before(until)
	if err := tx.Put(r.key, r.body, r.deadline); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	start := s.Now()
	if start.Before(now) || until.Sub(start) <= 5*time.Second {
		return ErrUnavailable
	}
	call, cancel := context.WithTimeout(ctx, until.Sub(start))
	defer cancel()
	if limit, _ := call.Deadline(); call.Err() != nil || time.Until(limit) <= 5*time.Second {
		return ErrUnavailable
	}
	outcome := send(call)
	return s.finishJob(ctx, r, outcome, start, s.Now().UTC())
}

// Re-read the exact attempt on definite contention over the shared SMTP
// observation. Never replay the external call or ACK an uncertain outcome.
func (s *Service) finishJob(ctx context.Context, held *jobRecord, outcome error, start, at time.Time) error {
	if at.Before(start) {
		return ErrUnavailable
	}
	for range 8 {
		tx := s.Begin(ctx)
		r, err := tx.jobRecord(held.key)
		if err != nil {
			return err
		}
		if r == nil || !r.valid(held.JobHistory) || r.Step != held.Step ||
			r.Publication != held.Publication || r.LastAttempt != held.LastAttempt ||
			r.Claim == nil || r.Claim.DeliveryID != held.Claim.DeliveryID ||
			!r.Claim.Until.Equal(held.Claim.Until) || !r.DueAt.Equal(held.DueAt) || !r.deadline.Equal(held.deadline) {
			return ErrUnavailable
		}
		now := s.Now()
		if now.Before(at) || !now.Before(r.Claim.Until) {
			return ErrUnavailable
		}
		tx.Before(r.Claim.Until)
		_, mail := r.body.(*queuedMessage)
		if mail {
			if err = s.observeSMTP(tx, at, outcome == nil); err != nil {
				return err
			}
		}
		terminal := outcome == nil || (mail && errors.Is(outcome, ErrRejectedDelivery))
		if terminal {
			err = tx.Delete(r.key)
		} else {
			r.Claim = nil
			err = tx.Put(r.key, r.body, r.deadline)
		}
		if err != nil {
			return err
		}
		if err = tx.Commit(); errors.Is(err, ErrConflict) {
			continue
		}
		if err != nil {
			return err
		}
		if !terminal {
			return ErrUnavailable
		}
		return nil
	}
	return ErrConflict
}
