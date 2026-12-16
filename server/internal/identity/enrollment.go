package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/mail"
	"strings"
	"time"
)

// A grant binds the next step to the exact account incarnation observed at
// issue. Only pending email changes need the proposed address itself.
type grant struct {
	Purpose, History, Account, Revision, Address, Session string
	Expires                                               time.Time
}

func (s *Service) issue(tx *Tx, kind string, g grant) (string, error) {
	raw, err := tx.Handle(kind)
	if err != nil {
		return "", err
	}
	g.History = s.History
	if g.Purpose == "recovery" || g.Purpose == "admin" {
		if err := s.rememberRecovery(tx, g); err != nil {
			return "", err
		}
	}
	tx.Before(g.Expires)
	return raw, tx.Create(Key(kind, raw), g, g.Expires)
}
func (s *Service) readGrant(tx *Tx, k, purpose string) (*grant, *Account, error) {
	var g grant
	ok, err := tx.Get(k, &g)
	if err != nil {
		return nil, nil, err
	}
	if !ok || g.History != s.History || g.Purpose != purpose || !s.Now().Before(g.Expires) {
		return nil, nil, ErrUnauthorized
	}
	tx.Before(g.Expires)
	var a Account
	ok, err = tx.Get(Key("account", g.Account), &a)
	if err != nil {
		return nil, nil, err
	}
	if !ok || a.ID != g.Account || a.Revision != g.Revision || a.Status == "suspended" || a.Status == "" {
		return nil, nil, ErrUnauthorized
	}
	return &g, &a, nil
}

func address(input string) (string, error) {
	a, err := mail.ParseAddress(input)
	if err != nil || a.Address != input || len(input) > 254 || strings.ContainsAny(input, "\r\n<>") {
		return "", ErrInvalid
	}
	at := strings.LastIndexByte(input, '@')
	if at <= 0 || at > 64 {
		return "", ErrInvalid
	}
	domain := strings.ToLower(input[at+1:])
	for _, part := range strings.Split(domain, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return "", ErrInvalid
		}
		for _, r := range part {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return "", ErrInvalid
			}
		}
	}
	return input[:at+1] + domain, nil
}
func (s *Service) privateKey(kind, value string) string {
	mac := hmac.New(sha256.New, s.PrivacyKey)
	mac.Write([]byte(value))
	return kind + "-" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (s *Service) pending(tx *Tx, email string, admin bool, expires time.Time) (*Account, error) {
	id, err := tx.Handle("account")
	if err != nil {
		return nil, err
	}
	a := &Account{ID: id, Email: email, Admin: admin, Status: "pending", Revision: Random()}
	return a, tx.Create(Key("account", id), a, expires)
}

// RequestLink queues a generic response for public signup and recovery.
// A new link does not grant the caller ownership of an email address.
func (s *Service) RequestLink(ctx context.Context, purpose, email, raw, proof string) error {
	email, err := address(email)
	if err != nil {
		return err
	}
	if err = s.Limit(ctx, "send", s.privateKey("addr", email)); err != nil {
		return err
	}
	tx := s.Begin(ctx)
	now := s.Now().UTC()
	expires := now.Add(s.LinkTTL)
	var owner string
	held, err := tx.Get(s.privateKey("email", email), &owner)
	if err != nil {
		return err
	}
	var a *Account
	var proposed string
	switch purpose {
	case "signup":
		if held {
			return nil
		}
		a, err = s.pending(tx, email, false, expires)
	case "recovery":
		if !held {
			return nil
		}
		var old Account
		found, e := tx.Get(Key("account", owner), &old)
		if e != nil {
			return e
		}
		if !found || old.ID != owner || old.Email != email || old.Status != "active" || old.Admin {
			return nil
		}
		a = &old
	case "email":
		_, a, err = s.authorizeEdit(tx, raw, proof)
		if err == nil && held {
			return ErrConflict
		}
		proposed = email
	default:
		return ErrInvalid
	}
	if err != nil {
		return err
	}
	token, err := s.issue(tx, "link", grant{Account: a.ID, Revision: a.Revision, Purpose: purpose, Address: proposed, Expires: expires})
	if err != nil {
		return err
	}
	if err = s.enqueue(tx, a.ID, email, purpose, token, expires); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) Verify(ctx context.Context, purpose, token string) (string, error) {
	tx := s.Begin(ctx)
	k := Key("link", token)
	g, a, err := s.readGrant(tx, k, purpose)
	if err != nil {
		return "", err
	}
	if err = tx.Delete(k); err != nil {
		return "", err
	}
	var raw string
	switch purpose {
	case "email":
		if a.Status != "active" || g.Address == "" || g.Address == a.Email {
			return "", ErrInvalid
		}
		if err = s.releaseAddress(tx, a); err != nil {
			return "", err
		}
		if err = tx.Create(s.privateKey("email", g.Address), a.ID, time.Time{}); err != nil {
			return "", err
		}
		if err = s.enqueue(tx, a.ID, a.Email, "changed", "", s.Now().Add(s.NotificationTTL)); err != nil {
			return "", err
		}
		a.Email = g.Address
		if err = s.save(tx, a, "change-email"); err != nil {
			return "", err
		}
	case "signup", "recovery":
		if (purpose == "signup" && a.Status != "pending") || (purpose == "recovery" && (a.Status != "active" || a.Admin)) {
			return "", ErrUnauthorized
		}
		g.Expires = s.Now().Add(s.GrantTTL)
		if purpose == "signup" {
			if err = tx.Put(Key("account", a.ID), a, g.Expires); err != nil {
				return "", err
			}
		}
		raw, err = s.issue(tx, "grant", *g)
		if err != nil {
			return "", err
		}
	default:
		return "", ErrInvalid
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return raw, nil
}
func (s *Service) releaseAddress(tx *Tx, a *Account) error {
	k := s.privateKey("email", a.Email)
	var owner string
	ok, err := tx.Get(k, &owner)
	if err != nil {
		return err
	}
	if !ok || owner != a.ID {
		return ErrConflict
	}
	return tx.Delete(k)
}
func (s *Service) save(tx *Tx, a *Account, action string) error {
	a.Revision = Random()
	if err := tx.Put(Key("account", a.ID), a, time.Time{}); err != nil {
		return err
	}
	if action != "" {
		return tx.Audit(a.ID, a.ID, action)
	}
	return nil
}
func (s *Service) authorizeEdit(tx *Tx, raw, proof string) (*Session, *Account, error) {
	sess, a, err := s.Session(tx, raw)
	if err != nil {
		return nil, nil, err
	}
	key := Key("proof", proof)
	g, _, err := s.readGrant(tx, key, "reauth")
	if err != nil {
		return nil, nil, err
	}
	if g.Session != sess.ID || g.Account != a.ID {
		return nil, nil, ErrUnauthorized
	}
	return sess, a, tx.Delete(key)
}

type ceremony struct {
	Mode, History, Account, Revision, Session, GrantKey string
	LoginBinding                                        string `json:",omitempty"`
	Expires                                             time.Time
	State                                               json.RawMessage
}
type Options struct {
	Challenge string          `json:"challenge"`
	PublicKey json.RawMessage `json:"publicKey"`
}

func (s *Service) BeginPasskey(ctx context.Context, mode, raw, authorization, proof string) (Options, error) {
	return s.beginPasskey(ctx, mode, raw, authorization, proof, "")
}

// BeginLogin starts a discoverable assertion even when an address was given.
// Neither an account nor a credential list is selected at this point.
func (s *Service) BeginLogin(ctx context.Context, email string) (Options, error) {
	if email != "" {
		canonical, err := address(email)
		if err != nil {
			return Options{}, err
		}
		email = canonical
	}
	return s.beginPasskey(ctx, "login", "", "", "", email)
}

func (s *Service) loginBinding(challenge, email string) string {
	// privateKey prefixes the output. Separate the MAC input as well so
	// neither the address index nor another ceremony has the same digest.
	return s.privateKey("login-email", "login-email\x00"+challenge+"\x00"+email)
}

func (s *Service) beginPasskey(ctx context.Context, mode, raw, authorization, proof, loginEmail string) (Options, error) {
	tx := s.Begin(ctx)
	c := ceremony{Mode: mode, History: s.History, Expires: s.Now().Add(s.ChallengeTTL)}
	var sess *Session
	var a *Account
	var err error
	switch mode {
	case "login":
	case "reauth":
		sess, a, err = s.Session(tx, raw)
	case "add":
		sess, a, err = s.authorizeEdit(tx, raw, proof)
	case "signup", "recovery":
		c.GrantKey = Key("grant", authorization)
		var g *grant
		g, a, err = s.enrollment(tx, c.GrantKey, mode)
		if err == nil && g.Expires.Before(c.Expires) {
			c.Expires = g.Expires
		}
	default:
		return Options{}, ErrInvalid
	}
	if err != nil {
		return Options{}, err
	}
	if sess != nil {
		c.Session = sess.ID
	}
	if a != nil {
		c.Account = a.ID
		c.Revision = a.Revision
	}
	if mode == "add" && len(a.Keys) >= s.MaxKeys {
		return Options{}, ErrInvalid
	}
	var displayName string
	if mode != "login" && mode != "reauth" {
		appearance, err := s.Appearance(tx)
		if err != nil {
			return Options{}, err
		}
		displayName = appearance.DisplayName
	}
	opts, state, err := s.Auth.Begin(mode, a, displayName)
	if err != nil {
		return Options{}, err
	}
	c.State = state
	handle, err := tx.Handle("challenge")
	if err != nil {
		return Options{}, err
	}
	if loginEmail != "" {
		// Older readers must reject this ceremony, not silently run an
		// unconstrained login when they do not understand the binding.
		c.Mode = "login-email"
		c.LoginBinding = s.loginBinding(handle, loginEmail)
	}
	tx.Before(c.Expires)
	if err = tx.Create(Key("challenge", handle), c, c.Expires); err != nil {
		return Options{}, err
	}
	if err = tx.Commit(); err != nil {
		return Options{}, err
	}
	return Options{handle, opts}, nil
}

func (s *Service) enrollment(tx *Tx, k, mode string) (*grant, *Account, error) {
	var stored grant
	found, err := tx.Get(k, &stored)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, nil, ErrUnauthorized
	}
	g, a, err := s.readGrant(tx, k, stored.Purpose)
	if err != nil {
		return nil, nil, err
	}
	expected := mode
	if a.Admin {
		if mode == "signup" {
			if err := setupOpen(tx); err != nil {
				return nil, nil, err
			}
			expected = "bootstrap"
		} else {
			expected = "admin"
		}
	}
	if g.Purpose != expected || (mode == "signup" && a.Status != "pending") || (mode == "recovery" && a.Status != "active") {
		return nil, nil, ErrUnauthorized
	}
	return g, a, nil
}

type Result struct{ Session, Proof, Email string }

func (s *Service) FinishPasskey(ctx context.Context, raw, challenge string, response json.RawMessage) (out Result, resultErr error) {
	tx := s.Begin(ctx)
	k := Key("challenge", challenge)
	var c ceremony
	ok, err := tx.Get(k, &c)
	if err != nil {
		return Result{}, err
	}
	if !ok || c.History != s.History || !s.Now().Before(c.Expires) {
		return Result{}, ErrUnauthorized
	}
	if c.Mode == "login-email" {
		if c.LoginBinding == "" {
			return Result{}, ErrUnauthorized
		}
		c.Mode = "login"
	} else if c.LoginBinding != "" {
		return Result{}, ErrUnauthorized
	}
	if c.Mode == "login" && s.OnLogin != nil {
		defer func() { s.OnLogin(resultErr == nil) }()
	}
	tx.Before(c.Expires)
	if err = tx.Delete(k); err != nil {
		return Result{}, err
	}
	var a *Account
	switch c.Mode {
	case "signup", "recovery":
		_, a, err = s.enrollment(tx, c.GrantKey, c.Mode)
		if err == nil {
			err = tx.Delete(c.GrantKey)
		}
	case "login":
		id, e := s.Auth.UserHandle(response)
		if e != nil {
			return Result{}, e
		}
		var account Account
		ok, err = tx.Get(Key("account", id), &account)
		if err == nil && (!ok || account.ID != id || account.Status != "active") {
			return Result{}, ErrUnauthorized
		}
		a = &account
	case "add", "reauth":
		var sess *Session
		sess, a, err = s.Session(tx, raw)
		if err == nil && sess.ID != c.Session {
			return Result{}, ErrUnauthorized
		}
	default:
		return Result{}, ErrUnauthorized
	}
	if err != nil {
		return Result{}, err
	}
	if c.Mode != "login" && (a.ID != c.Account || a.Revision != c.Revision) {
		return Result{}, ErrUnauthorized
	}
	cred, err := s.Auth.Finish(c.Mode, a, c.State, response)
	if err != nil || cred.ID == "" || len(cred.Data) > 8192 {
		return Result{}, ErrUnauthorized
	}
	var result Result
	if c.Mode == "login" || c.Mode == "reauth" {
		matched := false
		for i, key := range a.Keys {
			if key.ID == cred.ID {
				a.Keys[i] = cred
				matched = true
				break
			}
		}
		if !matched {
			return Result{}, ErrUnauthorized
		}
		if c.LoginBinding != "" && !hmac.Equal([]byte(c.LoginBinding), []byte(s.loginBinding(challenge, a.Email))) {
			return Result{}, ErrUnauthorized
		}
		if err = s.save(tx, a, ""); err != nil {
			return Result{}, err
		}
		if c.Mode == "login" {
			result.Session, err = s.newSession(tx, a, raw)
		} else {
			result.Proof, err = s.issue(tx, "proof", grant{Purpose: "reauth", Account: a.ID, Revision: a.Revision, Session: c.Session, Expires: s.Now().Add(s.ProofTTL)})
		}
	} else {
		err = s.register(tx, a, c.Mode, cred)
	}
	if err != nil {
		return Result{}, err
	}
	if err = tx.Commit(); err != nil {
		return Result{}, err
	}
	if c.Mode == "login" {
		result.Email = a.Email
	}
	return result, nil
}
func (s *Service) register(tx *Tx, a *Account, mode string, cred Credential) error {
	if err := tx.Create(Key("credential", cred.ID), true, time.Time{}); err != nil {
		return err
	}
	switch mode {
	case "signup":
		if err := tx.Create(s.privateKey("email", a.Email), a.ID, time.Time{}); err != nil {
			return err
		}
		before := *a
		a.Status = "active"
		if a.Admin {
			if err := updateRoster(tx, before, *a); err != nil {
				return err
			}
		}
	case "recovery":
		if a.Epoch == ^uint64(0) {
			return ErrInvalid
		}
		a.Keys = nil
		a.Epoch++
		if err := s.enqueue(tx, a.ID, a.Email, "replaced", "", s.Now().Add(s.NotificationTTL)); err != nil {
			return err
		}
	case "add":
	default:
		return ErrInvalid
	}
	if len(a.Keys) >= s.MaxKeys {
		return ErrInvalid
	}
	a.Keys = append(a.Keys, cred)
	return s.save(tx, a, mode)
}
