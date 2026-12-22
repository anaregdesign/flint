package identity

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"time"
)

// A distinct marker prevents either generation from binding the other's
// database. Attempt distinguishes concurrent offline initializers.
type deployment struct {
	CommandMode             bool `json:",omitempty"`
	Issuer, DeliveryHistory string
	Ready                   bool
	Attempt                 string `json:",omitempty"`
}

func (d *deployment) UnmarshalJSON(b []byte) error {
	type marker deployment
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode((*marker)(d)) != nil || d.DeliveryHistory == "" || d.Ready == (d.Attempt != "") {
		return ErrUnavailable
	}
	return nil
}

func reservedHistory(tx *Tx, history string) error {
	var reserved bool
	if _, err := tx.Get(Key("history", history), &reserved); err != nil {
		return err
	}
	if !reserved {
		return ErrUnavailable
	}
	return nil
}

// BeginBootstrap fences the previous deployment before reconciliation. A
// restart after an interrupted restore uses the new history and no previous
// history. The operator must already have fenced other clusters and verified
// any supplied restore evidence.
func (s *Service) BeginBootstrap(ctx context.Context, previous string) error {
	if !s.bound.IsZero() || s.History == "" || s.History == previous || s.Issuer == "" {
		return ErrUnavailable
	}
	tx := s.Begin(ctx)
	var old deployment
	found, err := tx.Get("deployment", &old)
	if err != nil {
		return err
	}
	if found {
		history := old.DeliveryHistory
		if old.CommandMode != s.CommandMode || old.Issuer != s.Issuer || history != cmp.Or(previous, s.History) {
			return ErrUnavailable
		}
		if err := reservedHistory(tx, history); err != nil {
			return err
		}
	} else if previous != "" {
		return ErrUnavailable
	}
	if !found || previous != "" {
		if err := tx.Create(Key("history", s.History), true, time.Time{}); err != nil {
			return err
		}
	}
	target := deployment{CommandMode: s.CommandMode, Issuer: s.Issuer, DeliveryHistory: s.History, Attempt: Random()}
	if err := tx.Put("deployment", target, time.Time{}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	check := s.Begin(ctx)
	var observed deployment
	if _, err := check.Get("deployment", &observed); err != nil {
		return err
	}
	if observed != target {
		return ErrConflict
	}
	s.bound = check.ops["deployment"].Version
	s.initializing = true
	return nil
}

// Initializing is true only on the offline service. Every transaction also
// checks its pinned deployment version in Flashlight.
func (s *Service) Initializing() bool {
	return s.initializing && !s.bound.IsZero()
}

// FinishBootstrap guards the census, reconciled policy and history again in
// the Apply publishing the checked deployment. A newer initializer wins
// by replacing the pinned deployment version.
func (s *Service) FinishBootstrap(ctx context.Context) error {
	if !s.Initializing() || !s.jobsChecked || s.ClientIDsTx == nil {
		return ErrUnavailable
	}
	tx := s.Begin(ctx)
	if err := reservedHistory(tx, s.History); err != nil {
		return err
	}
	if _, err := roster(tx); err != nil {
		return err
	}
	if _, err := s.ClientIDsTx(tx); err != nil {
		return err
	}
	if err := tx.Put("deployment", deployment{CommandMode: s.CommandMode, Issuer: s.Issuer, DeliveryHistory: s.History, Ready: true}, time.Time{}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.initializing, s.jobsChecked = false, false
	s.bound = time.Time{}
	return s.OpenReplica(ctx)
}

// OpenReplica validates existing state using only check operations. An
// uninitialized database, a prior format or an interrupted initialization always
// requires an operator. OIDC policy is validated separately before serving.
func (s *Service) OpenReplica(ctx context.Context) error {
	if !s.bound.IsZero() || s.History == "" || s.Issuer == "" {
		return ErrUnavailable
	}
	tx := s.Begin(ctx)
	var d deployment
	if _, err := tx.Get("deployment", &d); err != nil {
		return err
	}
	if d != (deployment{CommandMode: s.CommandMode, Issuer: s.Issuer, DeliveryHistory: s.History, Ready: true}) {
		return ErrUnavailable
	}
	if err := reservedHistory(tx, s.History); err != nil {
		return err
	}
	if _, err := roster(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.bound = tx.ops["deployment"].Version
	return nil
}

// Ready rejects an unfinished initialization or a replaced deployment.
func (s *Service) Ready(ctx context.Context) error {
	if s.bound.IsZero() || s.initializing {
		return ErrUnavailable
	}
	r, err := s.Store.Get(ctx, "deployment")
	if err != nil {
		return err
	}
	if !r.Version.Equal(s.bound) {
		return ErrUnavailable
	}
	return nil
}
