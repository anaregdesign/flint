package identity

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"slices"
	"strings"
	"time"
)

// ExternalProvider authenticates a subject at one operator-pinned issuer.
// The adapter verifies the ID token. No mailbox or profile can identify a link.
type ExternalProvider interface {
	Issuer() string
	ClientID() string
	Start(ctx context.Context, state, nonce, verifier string) (string, error)
	Exchange(ctx context.Context, code, nonce, verifier string, start time.Time) (subject string, err error)
}

// ClearAccessOptions retires alternative credentials on account deletion,
// credential replacement or transition to a protected role.
func (tx *Tx) ClearAccessOptions(a *Account) error {
	a.RecoveryCodes = nil
	return tx.unlinkProvider(a)
}

func (tx *Tx) unlinkProvider(a *Account) error {
	if a.ExternalKey == "" {
		return nil
	}
	var owner externalBinding
	found, err := tx.Get(a.ExternalKey, &owner)
	if err != nil {
		return err
	}
	if !found || owner.Account != a.ID {
		return ErrUnavailable
	}
	if err := tx.Delete(a.ExternalKey); err != nil {
		return err
	}
	a.ExternalKey = ""
	return nil
}

func (a *Account) alternativeAccess() bool {
	return a.Status == "active" && a.Staff == "" && a.recoveryPurpose() == "recovery"
}

// Invite uses the normal signup link and admission budget. A pending invite
// never reserves a mailbox, starts a session or grants application membership.
// Return a verified actor for failure audit only, never to the browser.
func (s *Service) Invite(ctx context.Context, raw, proof, email string) (actor string, err error) {
	tx := s.Begin(ctx)
	admin, err := s.Admin(tx, raw)
	if err != nil {
		var denied *RoleDenied
		if errors.As(err, &denied) {
			actor = denied.Actor
		}
		return actor, err
	}
	actor = admin.Actor()
	if err := admin.AuthorizeChange(proof); err != nil {
		return actor, err
	}
	email, err = address(email)
	if err != nil {
		return actor, err
	}
	if err := s.admitLink(ctx, "signup", email); err != nil {
		return actor, err
	}
	if held, err := tx.Get(s.privateKey("email", email), nil); err != nil {
		return actor, err
	} else if held {
		return actor, ErrConflict
	}
	expires := s.Now().UTC().Add(s.LinkTTL)
	a, err := s.pending(tx, email, false, expires)
	if err != nil {
		return actor, err
	}
	token, err := s.issue(tx, "link", grant{Account: a.ID, Revision: a.Revision, Purpose: "signup", Invited: true, Expires: expires})
	if err != nil {
		return actor, err
	}
	if err := s.enqueue(tx, a.ID, email, "signup", token, expires); err != nil {
		return actor, err
	}
	if err := tx.Audit(actor, a.ID, "invite"); err != nil {
		return actor, err
	}
	return actor, tx.Commit()
}

// ReplaceRecoveryCodes returns new values once, only after confirmed commit.
// An empty replacement is an explicit revocation.
func (s *Service) ReplaceRecoveryCodes(ctx context.Context, raw, proof string, revoke bool) ([]string, error) {
	tx := s.Begin(ctx)
	_, a, err := s.authorizeEdit(tx, raw, proof)
	if err != nil {
		return nil, err
	}
	if !a.alternativeAccess() {
		return nil, ErrForbidden
	}
	var codes []string
	a.RecoveryCodes = nil
	if !revoke {
		tx.disclosureSession = raw
		for range 8 {
			var secret [16]byte
			rand.Read(secret[:])
			code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret[:])
			codes = append(codes, code)
			a.RecoveryCodes = append(a.RecoveryCodes, s.privateKey("offline", a.ID+"."+code))
		}
	}
	if err := s.save(tx, a, "offline-codes"); err != nil {
		return nil, err
	}
	if err := s.notifySecurity(tx, a, "offline-codes"); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return codes, nil
}

// RecoverByCode exchanges a stored offline secret for the same short-lived
// replacement grant used by mailbox recovery. It never authenticates a session.
func (s *Service) RecoverByCode(ctx context.Context, email, code string) (string, error) {
	email, err := address(email)
	code = strings.ToUpper(strings.TrimSpace(code))
	if err != nil || len(code) != 26 {
		return "", ErrUnauthorized
	}
	tx := s.Begin(ctx)
	var id string
	ok, err := tx.Get(s.privateKey("email", email), &id)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrUnauthorized
	}
	var a Account
	ok, err = tx.Get(Key("account", id), &a)
	if err != nil {
		return "", err
	}
	if !ok || a.ID != id || a.Email != email || !a.alternativeAccess() {
		return "", ErrUnauthorized
	}
	i := slices.Index(a.RecoveryCodes, s.privateKey("offline", id+"."+code))
	if i < 0 {
		return "", ErrUnauthorized
	}
	a.RecoveryCodes = slices.Delete(a.RecoveryCodes, i, i+1)
	if err := s.save(tx, &a, "offline-recovery"); err != nil {
		return "", err
	}
	g, err := s.issue(tx, "grant", grant{Purpose: "recovery", Account: id, Revision: a.Revision, Expires: s.Now().Add(s.GrantTTL)})
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return g, nil
}

type AccessStatus struct {
	Linked    bool `json:"linked"`
	Remaining int  `json:"remaining"`
}

func (s *Service) AccessStatus(ctx context.Context, raw string) (AccessStatus, error) {
	for range 3 {
		status, err := s.readAccessStatus(ctx, raw)
		if !errors.Is(err, ErrConflict) {
			return status, err
		}
	}
	return AccessStatus{}, ErrConflict
}

func (s *Service) readAccessStatus(ctx context.Context, raw string) (AccessStatus, error) {
	tx := s.Begin(ctx)
	_, a, err := s.Session(tx, raw)
	if err != nil {
		return AccessStatus{}, err
	}
	if !a.alternativeAccess() {
		return AccessStatus{}, ErrForbidden
	}
	if err := tx.Commit(); err != nil {
		return AccessStatus{}, err
	}
	return AccessStatus{Linked: a.ExternalKey != "", Remaining: len(a.RecoveryCodes)}, nil
}

type externalBinding struct {
	Account  string
	LinkedAt time.Time
}

type externalFlow struct {
	History, Issuer, Client, Browser, Nonce, Verifier, Prior, Flow string
	Account, Revision, ProofKey                                    string
	Started, Expires                                               time.Time
}

type ExternalStart struct{ Redirect, Browser string }

func (s *Service) BeginExternal(ctx context.Context, raw, proof, flow string, link bool) (ExternalStart, error) {
	p := s.ExternalOIDC
	if p == nil || link != (proof != "") || flow != "" && (link || len(flow) != 43) {
		return ExternalStart{}, ErrInvalid
	}
	tx := s.Begin(ctx)
	browser, state := Random(), Random()
	now := s.Now().UTC()
	f := externalFlow{History: s.History, Issuer: p.Issuer(), Client: p.ClientID(), Browser: Key("browser", browser),
		Nonce: Random(), Verifier: Random(), Prior: Key("session", raw), Flow: flow, Started: now, Expires: now.Add(s.FlowTTL)}
	if link {
		_, a, err := s.Session(tx, raw)
		if err != nil {
			return ExternalStart{}, err
		}
		if !a.alternativeAccess() || a.ExternalKey != "" {
			return ExternalStart{}, ErrForbidden
		}
		f.Account, f.Revision, f.ProofKey = a.ID, a.Revision, Key("proof", proof)
		g, _, err := s.readGrant(tx, f.ProofKey, "reauth")
		if err != nil {
			return ExternalStart{}, err
		}
		if g.Session != f.Prior || g.Account != a.ID {
			return ExternalStart{}, ErrUnauthorized
		}
		if g.Expires.Before(f.Expires) {
			f.Expires = g.Expires
		}
	}
	redirect, err := p.Start(ctx, state, f.Nonce, f.Verifier)
	if err != nil {
		return ExternalStart{}, err
	}
	tx.Before(f.Expires)
	if err := tx.Create(Key("external-flow", state), f, f.Expires); err != nil {
		return ExternalStart{}, err
	}
	if err := tx.Commit(); err != nil {
		return ExternalStart{}, err
	}
	return ExternalStart{Redirect: redirect, Browser: browser}, nil
}

func (s *Service) consumeExternalFlow(tx *Tx, raw, browser, state string) (externalFlow, error) {
	p := s.ExternalOIDC
	if p == nil || len(browser) != 43 || len(state) != 43 {
		return externalFlow{}, ErrUnauthorized
	}
	k := Key("external-flow", state)
	var f externalFlow
	found, err := tx.Get(k, &f)
	if err != nil {
		return externalFlow{}, err
	}
	if !found || !s.Now().Before(f.Expires) || f.History != s.History || f.Issuer != p.Issuer() || f.Client != p.ClientID() ||
		f.Browser != Key("browser", browser) || f.Prior != Key("session", raw) {
		return externalFlow{}, ErrUnauthorized
	}
	tx.Before(f.Expires)
	return f, tx.Delete(k)
}

// CancelExternal discards a provider attempt. The browser may retry the
// original RP request with a passkey, without replacing its current session.
func (s *Service) CancelExternal(ctx context.Context, raw, browser, state string) (string, error) {
	tx := s.Begin(ctx)
	f, err := s.consumeExternalFlow(tx, raw, browser, state)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return f.Flow, nil
}

type ExternalResult struct{ Session, Flow string }

// FinishExternal consumes the browser-bound transaction with the link or
// session. Link proofs are checked twice and consumed only in the final batch.
func (s *Service) FinishExternal(ctx context.Context, raw, browser, state, code string) (ExternalResult, error) {
	if code == "" || len(code) > 4096 {
		return ExternalResult{}, ErrUnauthorized
	}
	tx := s.Begin(ctx)
	f, err := s.consumeExternalFlow(tx, raw, browser, state)
	if err != nil {
		return ExternalResult{}, err
	}
	sub, err := s.ExternalOIDC.Exchange(ctx, code, f.Nonce, f.Verifier, f.Started)
	if err != nil {
		return ExternalResult{}, err
	}
	if sub == "" {
		return ExternalResult{}, ErrUnauthorized
	}
	key := s.privateKey("external", Key("subject", f.Issuer, sub))
	var out ExternalResult
	if f.Account != "" {
		_, a, err := s.Session(tx, raw)
		if err != nil {
			return ExternalResult{}, err
		}
		g, _, err := s.readGrant(tx, f.ProofKey, "reauth")
		if err != nil {
			return ExternalResult{}, err
		}
		if g.Session != f.Prior || g.Account != a.ID || a.ID != f.Account || a.Revision != f.Revision || !a.alternativeAccess() || a.ExternalKey != "" {
			return ExternalResult{}, ErrUnauthorized
		}
		if err := tx.Delete(f.ProofKey); err != nil {
			return ExternalResult{}, err
		}
		if err := tx.Create(key, externalBinding{a.ID, s.Now().UTC()}, time.Time{}); err != nil {
			return ExternalResult{}, err
		}
		a.ExternalKey = key
		if err := s.save(tx, a, "external-linked"); err != nil {
			return ExternalResult{}, err
		}
		if err := s.notifySecurity(tx, a, "external-linked"); err != nil {
			return ExternalResult{}, err
		}
	} else {
		var binding externalBinding
		found, err := tx.Get(key, &binding)
		if err != nil {
			return ExternalResult{}, err
		}
		if !found || binding.LinkedAt.IsZero() || binding.LinkedAt.After(f.Started) {
			return ExternalResult{}, ErrUnauthorized
		}
		id := binding.Account
		var a Account
		found, err = tx.Get(Key("account", id), &a)
		if err != nil {
			return ExternalResult{}, err
		}
		if !found || a.ID != id || a.ExternalKey != key || !a.alternativeAccess() {
			return ExternalResult{}, ErrUnauthorized
		}
		out.Session, err = s.newSession(tx, &a, raw)
		if err != nil {
			return ExternalResult{}, err
		}
		out.Flow = f.Flow
		if err := tx.Audit(id, id, "external-login"); err != nil {
			return ExternalResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ExternalResult{}, err
	}
	return out, nil
}

func (s *Service) UnlinkExternal(ctx context.Context, raw, proof string) error {
	tx := s.Begin(ctx)
	_, a, err := s.authorizeEdit(tx, raw, proof)
	if err != nil {
		return err
	}
	if a.ExternalKey == "" {
		return ErrInvalid
	}
	if err := tx.unlinkProvider(a); err != nil {
		return err
	}
	if err := advanceEpoch(a); err != nil {
		return err
	}
	if err := tx.AccountEvent(a.ID, "session.revoked"); err != nil {
		return err
	}
	if err := s.save(tx, a, "external-unlinked"); err != nil {
		return err
	}
	if err := s.notifySecurity(tx, a, "external-unlinked"); err != nil {
		return err
	}
	return tx.Commit()
}
