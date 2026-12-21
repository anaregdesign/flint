package identity

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

var ErrForbidden = errors.New("administrator access denied")

// AdminState is guarded with every change to active membership, including
// operator actions. Initialized survives suspension, deletion and restore.
type AdminState struct {
	Active      uint64
	Initialized bool
}

const rosterKey = "admin-state"

func roster(tx *Tx) (AdminState, error) {
	var state AdminState
	ok, err := tx.Get(rosterKey, &state)
	if err != nil {
		return state, err
	}
	if !ok || !state.Initialized && state.Active != 0 {
		return state, ErrUnavailable
	}
	return state, nil
}

func setupOpen(tx *Tx) error {
	state, err := roster(tx)
	if err != nil {
		return err
	}
	if state.Initialized {
		return ErrConflict
	}
	return nil
}

func counted(a Account) bool { return a.Admin && a.Status == "active" }

func updateRoster(tx *Tx, before, after Account) error {
	r, err := roster(tx)
	if err != nil {
		return err
	}
	if before.ID != after.ID {
		return ErrInvalid
	}
	if before.Status == "pending" && counted(after) {
		if r.Initialized {
			return ErrConflict
		}
		r.Initialized = true
	} else if !r.Initialized && (before.Admin || after.Admin) {
		return ErrUnavailable
	}
	if counted(before) == counted(after) {
		return nil
	}
	if counted(after) {
		if r.Active == ^uint64(0) {
			return ErrConflict
		}
		r.Active++
	} else {
		if r.Active <= 1 {
			return ErrConflict
		}
		r.Active--
	}
	return tx.Put(rosterKey, r, time.Time{})
}

func advanceEpoch(a *Account) error {
	if a.Epoch == ^uint64(0) {
		return ErrConflict
	}
	a.Epoch++
	return nil
}

// Both trusted provisioning and the browser console use this guarded path.
// The caller separately authenticates the actor and appends the audit event.
func (s *Service) changeStatus(tx *Tx, a *Account, action string) error {
	before := *a
	switch action {
	case "promote", "demote":
		if a.Status != "active" || a.Admin == (action == "promote") {
			return ErrInvalid
		}
		if err := tx.ClearAccessOptions(a); err != nil {
			return err
		}
		a.Staff = ""
		a.Admin = !a.Admin
		// Demotion cannot silently enable mailbox recovery.
		a.RecoveryLocked = true
		if err := advanceEpoch(a); err != nil {
			return err
		}
	case "suspend":
		if a.Status != "active" {
			return ErrInvalid
		}
		a.Status = "suspended"
		if err := advanceEpoch(a); err != nil {
			return err
		}
	case "reinstate":
		if a.Status != "suspended" {
			return ErrInvalid
		}
		a.Status = "active"
	case "delete":
		if a.Status != "suspended" && a.Status != "active" {
			return ErrInvalid
		}
		if err := tx.ClearAccessOptions(a); err != nil {
			return err
		}
		if err := tx.DeleteCenter(a.ID); err != nil {
			return err
		}
		*a = Account{ID: a.ID}
	default:
		return ErrInvalid
	}
	// A concurrent registration must either be included in this closure
	// or lose its account guard. Reinstatement never reopens an application.
	if action == "suspend" || action == "delete" {
		if s.DisableOwnedClientsTx == nil {
			return ErrUnavailable
		}
		if err := s.DisableOwnedClientsTx(tx, before.ID); err != nil {
			return err
		}
	}
	if err := updateRoster(tx, before, *a); err != nil {
		return err
	}
	if action != "delete" {
		return s.save(tx, a, "")
	}
	if err := s.releaseAddress(tx, &before); err != nil {
		return err
	}
	for _, key := range []string{Key("profile", a.ID), Key("recovery-window", a.ID), Key("avatar", a.ID)} {
		if _, err := tx.Get(key, nil); err != nil {
			return err
		}
		if err := tx.Delete(key); err != nil {
			return err
		}
	}
	if err := tx.Put(Key("account", a.ID), a, time.Time{}); err != nil {
		return err
	}
	now := s.Now()
	return tx.Create(Key("purge", a.ID), purgeJob{Job: s.newJob(now), Account: a.ID}, now)
}

// Admin binds both the viewing session and the live role to the decision.
// A failed role check cannot be upgraded by passing a valid proof.
type Admin struct {
	tx                       *Tx
	actor, session, resolved string
	canChange                bool
	staff                    string
}

// RoleDenied identifies an authenticated actor for audit only.
type RoleDenied struct{ Actor string }

func (*RoleDenied) Error() string { return ErrForbidden.Error() }
func (*RoleDenied) Unwrap() error { return ErrForbidden }

func (s *Service) Admin(tx *Tx, raw string) (*Admin, error) {
	return s.AdminFor(tx, raw, "")
}

// AdminFor admits a narrowly delegated console view. All other endpoints
// call Admin and continue to require a full administrator.
func (s *Service) AdminFor(tx *Tx, raw, permission string) (*Admin, error) {
	sess, a, err := s.Session(tx, raw)
	if err != nil {
		return nil, err
	}
	if !a.Admin && (permission == "" || a.Staff != permission || !a.RecoveryLocked) {
		return nil, &RoleDenied{a.ID}
	}
	return &Admin{tx: tx, actor: a.ID, session: sess.ID, staff: a.Staff}, nil
}

func (a *Admin) Actor() string          { return a.actor }
func (a *Admin) ResolvedTarget() string { return a.resolved }
func (a *Admin) SessionID() string      { return a.session }
func (a *Admin) AuthorizeChange(proof string) error {
	if a.staff != "" && a.staff != "clients" {
		return ErrForbidden
	}
	if proof == "" || a.canChange {
		return ErrUnauthorized
	}
	key := Key("proof", proof)
	g, account, err := a.tx.s.readGrant(a.tx, key, "reauth")
	if err != nil {
		return err
	}
	if (!account.Admin && (a.staff == "" || a.staff != account.Staff || !account.RecoveryLocked)) || g.Session != a.session || g.Account != a.actor {
		return ErrForbidden
	}
	if err = a.tx.Delete(key); err != nil {
		return err
	}
	// A delegated client change runs in the registry after verification.
	// Never grant the actor authority over the identity administration API.
	a.canChange = a.staff == ""
	return nil
}

func (a *Admin) target(id string) (*Account, error) {
	var target Account
	found, err := a.tx.Get(Key("account", id), &target)
	if err != nil {
		return nil, err
	}
	if !found || id == "" || target.ID != id || (target.Status != "active" && target.Status != "suspended") {
		return nil, ErrInvalid
	}
	return &target, nil
}

type AdminCommand struct {
	Action   string `json:"action"`
	Proof    string `json:"proof"`
	Account  string `json:"account"`
	ID       string `json:"id"`
	ClientID string `json:"client_id"`
}

func (a *Admin) Change(c AdminCommand) error {
	if !a.canChange {
		return ErrForbidden
	}
	a.canChange = false
	tx, s := a.tx, a.tx.s
	if a.staff != "" {
		return ErrForbidden
	}
	if c.Action == "retry-mail" {
		if !strings.HasPrefix(c.ID, "mail-") || c.Account != "" || c.ClientID != "" {
			return ErrInvalid
		}
		if err := s.RetryMail(tx, c.ID); err != nil {
			return err
		}
		return tx.Audit(a.actor, c.ID, c.Action)
	}
	if c.Account == a.actor {
		a.resolved = a.actor
		return ErrForbidden
	}
	target, err := a.target(c.Account)
	if err != nil {
		return err
	}
	a.resolved = target.ID
	if (c.ID != "") != (c.Action == "revoke-session" || c.Action == "remove-key" || c.Action == "set-staff") || (c.ClientID != "") != (c.Action == "withdraw") {
		return ErrInvalid
	}
	switch c.Action {
	case "set-staff":
		if target.Status != "active" || target.Admin || !slices.Contains([]string{"support", "audit", "clients", "none"}, c.ID) {
			return ErrInvalid
		}
		role := c.ID
		if role == "none" {
			role = ""
		}
		if role == target.Staff {
			return ErrInvalid
		}
		if err = tx.ClearAccessOptions(target); err != nil {
			return err
		}
		target.Staff = role
		target.RecoveryLocked = true
		if err = advanceEpoch(target); err == nil {
			err = s.save(tx, target, "")
		}
	case "suspend", "reinstate", "delete", "promote", "demote":
		err = s.changeStatus(tx, target, c.Action)
	case "remove-key", "revoke-all":
		if c.Action == "remove-key" {
			i := slices.IndexFunc(target.Keys, func(k Credential) bool { return Key("passkey", k.ID) == c.ID })
			if err = s.removeCredential(tx, target, i); err != nil {
				return err
			}
			// Unlike ordinary self-removal, an administrator revokes all sessions.
			if err = tx.AccountEvent(target.ID, "session.revoked"); err != nil {
				return err
			}
		}
		if err = advanceEpoch(target); err == nil {
			err = s.save(tx, target, "")
		}
	case "revoke-session":
		err = s.revokeSession(tx, target.ID, a.session, c.ID)
	case "cancel-recovery":
		err = s.save(tx, target, "")
	case "withdraw":
		err = tx.WithdrawConsent(target.ID, c.ClientID)
	default:
		return ErrInvalid
	}
	if err != nil {
		return err
	}
	return tx.Audit(a.actor, target.ID, c.Action)
}

type recoveryWindow struct {
	Revision, History string
	Until             time.Time
}

// This summary is advisory. Only the actual live grant can authorize recovery.
func (s *Service) rememberRecovery(tx *Tx, g grant) error {
	key := Key("recovery-window", g.Account)
	var window recoveryWindow
	exists, err := tx.Get(key, &window)
	if err != nil {
		return err
	}
	if exists && window.Revision == g.Revision && window.History == s.History && !window.Until.Before(g.Expires) {
		return nil
	}
	return tx.Put(key, recoveryWindow{g.Revision, s.History, g.Expires}, g.Expires)
}

func (s *Service) AuditFailure(ctx context.Context, actor, target, action, outcome string) error {
	tx := s.Begin(ctx)
	if err := tx.audit(actor, target, action, outcome); err != nil {
		return err
	}
	return tx.Commit()
}
