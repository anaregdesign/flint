package identity

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// Issuance and redemption both select the required evidence from current
// account state. The browser cannot choose a recovery path or a role.
func (a *Account) recoveryPurpose() string {
	switch {
	case a.Admin:
		return "admin"
	case a.RecoveryLocked || a.Staff != "":
		return "protected"
	default:
		return "recovery"
	}
}

func (s *Service) notifySecurity(tx *Tx, a *Account, purpose string) error {
	return s.enqueue(tx, a.ID, a.Email, purpose, "", s.Now().Add(s.NotificationTTL))
}

// The credential reservation survives for the lifetime of the issuer.
func (s *Service) removeCredential(tx *Tx, a *Account, i int) error {
	if i < 0 || len(a.Keys) < 2 {
		return ErrInvalid
	}
	a.Keys = slices.Delete(a.Keys, i, i+1)
	return s.notifySecurity(tx, a, "key-removed")
}

type SessionPage struct {
	Sessions []AdminSession `json:"sessions"`
	Next     string         `json:"next"`
}

// Sessions shares bounded session discovery with the console. Scope its
// cursors to a different view and never accept a caller-supplied owner.
func (s *Service) Sessions(ctx context.Context, raw, cursor string) (SessionPage, error) {
	for range 3 {
		tx := s.Begin(ctx)
		sess, a, err := s.Session(tx, raw)
		if err != nil {
			return SessionPage{}, err
		}
		rows, next, err := s.AdminSessions(tx, AdminFilter{
			ActorID: a.ID, Current: sess.ID, AccountID: a.ID, Personal: true, Cursor: cursor,
		})
		if err != nil {
			return SessionPage{}, err
		}
		// Parallel page loaders may advance this browser's idle deadline.
		if err = tx.Commit(); errors.Is(err, ErrConflict) {
			continue
		} else if err != nil {
			return SessionPage{}, err
		}
		return SessionPage{Sessions: rows, Next: next}, nil
	}
	return SessionPage{}, ErrConflict
}

func (s *Service) revokeSession(tx *Tx, owner, current, id string) error {
	if !strings.HasPrefix(id, "session-") || len(id) != len(Key("session", "")) || id == current {
		return ErrInvalid
	}
	_, live, err := s.sessionRow(tx, id, owner, current)
	if err != nil {
		return err
	}
	if !live {
		return ErrInvalid
	}
	return tx.Delete(id)
}

type SecurityChange struct {
	Action, Proof, ID string
	Label             *string
}

// ChangeSecurity commits exactly one authenticated change. A session is
// independent of the passkeys used on the device, so loss revokes all.
func (s *Service) ChangeSecurity(ctx context.Context, raw string, change SecurityChange) error {
	needsID := change.Action == "revoke-session" || change.Action == "lost-key" || change.Action == "label-key"
	if needsID != (change.ID != "") || (change.Action == "label-key") != (change.Label != nil) {
		return ErrInvalid
	}
	tx := s.Begin(ctx)
	sess, a, err := s.authorizeEdit(tx, raw, change.Proof)
	if err != nil {
		return err
	}
	switch change.Action {
	case "revoke-session":
		if err = s.revokeSession(tx, a.ID, sess.ID, change.ID); err != nil {
			return err
		}
		if err = tx.Audit(a.ID, a.ID, change.Action); err != nil {
			return err
		}
		return tx.Commit()
	case "lost-key", "revoke-all":
		if change.Action == "lost-key" {
			i := slices.IndexFunc(a.Keys, func(c Credential) bool { return c.ID == change.ID })
			if err = s.removeCredential(tx, a, i); err != nil {
				return err
			}
		}
		if err = advanceEpoch(a); err != nil {
			return err
		}
	case "label-key":
		i := slices.IndexFunc(a.Keys, func(c Credential) bool { return c.ID == change.ID })
		if i < 0 {
			return ErrInvalid
		}
		label := *change.Label
		if label != "" {
			label, err = NormalizeDisplayName(label)
			if err != nil {
				return err
			}
		}
		a.Keys[i].Label = label
	case "lock-recovery", "unlock-recovery":
		lock := change.Action == "lock-recovery"
		if a.Admin || a.Staff != "" || a.RecoveryLocked == lock || lock && len(a.Keys) < 2 {
			return ErrInvalid
		}
		a.RecoveryLocked = lock
		purpose := "recovery-unlocked"
		if lock {
			if a.ExternalKey != "" {
				if err := tx.AccountEvent(a.ID, "session.revoked"); err != nil {
					return err
				}
				if err := advanceEpoch(a); err != nil {
					return err
				}
			}
			if err := tx.ClearAccessOptions(a); err != nil {
				return err
			}
			purpose = "recovery-locked"
		}
		if err = s.notifySecurity(tx, a, purpose); err != nil {
			return err
		}
	default:
		return ErrInvalid
	}
	if err = s.save(tx, a, change.Action); err != nil {
		return err
	}
	return tx.Commit()
}
