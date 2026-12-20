package identity

import (
	"cmp"
	"context"
	"time"
)

// Older binaries see no history after upgrade, including while the offline
// job is incomplete. Attempt distinguishes concurrent initializers even
// between a successful Apply and its subsequent version read.
type deployment struct {
	Issuer, HistoryV4 string
	Ready             bool
	Attempt           string `json:",omitempty"`
	HistoryV3         string `json:",omitempty"`
	HistoryV2         string `json:",omitempty"`
	History           string `json:",omitempty"`
}

func (d deployment) current() (string, error) {
	var history string
	for _, h := range []string{d.HistoryV4, d.HistoryV3, d.HistoryV2, d.History} {
		if h == "" {
			continue
		}
		if history != "" {
			return "", ErrUnavailable
		}
		history = h
	}
	if d.HistoryV4 == "" {
		if history == "" || d.Ready || d.Attempt != "" {
			return "", ErrUnavailable
		}
	} else if d.Ready == (d.Attempt != "") {
		// Exactly one phase is valid: ready, or a pending attempt.
		return "", ErrUnavailable
	}
	return history, nil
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

// BeginBootstrap fences the previous deployment before any migration. A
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
		history, err := old.current()
		if err != nil || old.Issuer != s.Issuer || history != cmp.Or(previous, s.History) {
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
	target := deployment{Issuer: s.Issuer, HistoryV4: s.History, Attempt: Random()}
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
// the Apply publishing the fully converted format. A newer initializer wins
// by replacing the pinned deployment version.
func (s *Service) FinishBootstrap(ctx context.Context) error {
	if !s.Initializing() || !s.migrated || s.ClientIDsTx == nil {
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
	if err := tx.Put("deployment", deployment{Issuer: s.Issuer, HistoryV4: s.History, Ready: true}, time.Time{}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.initializing, s.migrated = false, false
	s.bound = time.Time{}
	return s.OpenReplica(ctx)
}

// OpenReplica validates existing state using only check operations. An
// uninitialized database, a legacy writer or an interrupted migration always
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
	if d != (deployment{Issuer: s.Issuer, HistoryV4: s.History, Ready: true}) {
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
