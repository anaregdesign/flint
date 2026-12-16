package oidc

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/anaregdesign/flint/server/internal/identity"
)

// A pending transaction is bound to a different cookie from the login session.
// Visiting an email link in another browser cannot transfer the transaction.
type flow struct {
	Issuer, History, Client, Redirect, Challenge, Nonce, State string
	Version                                                    uint64
	Scopes, Claims, Prompts                                    []string
	MaxAge                                                     *int64
	Start, Expires                                             time.Time
	Browser, Previous, Session                                 string
}

type grant struct {
	Issuer, History, Client, Account, Sector, Subject string
	Epoch, ClientEpoch                                uint64
	Scopes, Claims                                    []string
	ConsentRequired                                   bool
}

type codeRecord struct {
	Grant                      grant
	Version                    uint64
	Redirect, Challenge, Nonce string
	AuthTime, Expires          time.Time
}

type decision struct {
	target string
	cookie *http.Cookie
	value  any
}

func (d decision) respond(w http.ResponseWriter, r *http.Request, redirect bool) {
	if d.cookie != nil {
		http.SetCookie(w, d.cookie)
	}
	if redirect {
		http.Redirect(w, r, d.target, http.StatusSeeOther)
		return
	}
	if d.value != nil {
		reply(w, 200, d.value)
		return
	}
	reply(w, 200, map[string]string{"redirect": d.target})
}

func parameters(r *http.Request) (url.Values, bool) {
	raw := r.URL.RawQuery
	if r.Method == http.MethodPost {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if raw != "" || err != nil || media != "application/x-www-form-urlencoded" {
			return nil, false
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, 16385))
		if err != nil {
			return nil, false
		}
		raw = string(b)
	}
	if len(raw) > 16384 {
		return nil, false
	}
	v, err := url.ParseQuery(raw)
	for k, vs := range v {
		if len(vs) != 1 || !utf8.ValidString(vs[0]) || !utf8.ValidString(k) {
			return nil, false
		}
	}
	return v, err == nil
}

func (f *flow) callback(field, value string) decision {
	p := url.Values{field: {value}}
	if f.State != "" {
		p.Set("state", f.State)
	}
	sep := "?"
	if strings.Contains(f.Redirect, "?") {
		sep = "&"
	}
	return decision{target: f.Redirect + sep + p.Encode()}
}

func (srv *Server) parseAuth(q url.Values, c *client) (flow, string) {
	now := srv.s.Now().UTC()
	f := flow{Issuer: srv.s.Issuer, History: srv.s.History, Client: c.ID, Version: c.version, State: q.Get("state"),
		Redirect: q.Get("redirect_uri"), Challenge: q.Get("code_challenge"), Nonce: q.Get("nonce"),
		Start: now, Expires: now.Add(srv.s.FlowTTL), Claims: []string{}}
	if q.Has("request") {
		return f, "request_not_supported"
	}
	if q.Has("request_uri") {
		return f, "request_uri_not_supported"
	}
	if q.Get("response_type") != "code" {
		return f, "unsupported_response_type"
	}
	challenge, ok := decoded(f.Challenge)
	if !ok || len(challenge) != 32 || q.Get("code_challenge_method") != "S256" ||
		q.Has("response_mode") && q.Get("response_mode") != "query" || q.Has("claims") ||
		q.Has("subject_type") || q.Has("sector_identifier_uri") || q.Has("registration") {
		return f, "invalid_request"
	}
	if q.Has("prompt") {
		f.Prompts = strings.Split(q.Get("prompt"), " ")
		if !subset(f.Prompts, []string{"login", "consent", "select_account", "none"}) ||
			f.has("none") && len(f.Prompts) > 1 {
			return f, "invalid_request"
		}
	}
	if q.Has("max_age") {
		age, err := strconv.ParseUint(q.Get("max_age"), 10, 63)
		if err != nil {
			return f, "invalid_request"
		}
		n := int64(age)
		f.MaxAge = &n
	}
	f.Scopes = strings.Split(q.Get("scope"), " ")
	if !slices.Contains(f.Scopes, "openid") || !subset(f.Scopes, c.scopes) {
		return f, "invalid_scope"
	}
	for _, name := range claimNames {
		if slices.Contains(c.Claims, name) && slices.Contains(f.Scopes, claimScope(name)) {
			f.Claims = append(f.Claims, name)
		}
	}
	return f, ""
}

func (f *flow) has(prompt string) bool { return slices.Contains(f.Prompts, prompt) }

func (f *flow) current(sess *identity.Session, now time.Time) bool {
	if sess == nil {
		return false
	}
	if f.MaxAge == nil {
		return true
	}
	if *f.MaxAge == 0 {
		return f.Previous != "" && f.Previous != sess.ID && !sess.AuthTime.Before(f.Start)
	}
	return now.Unix()-sess.AuthTime.Unix() <= *f.MaxAge
}

func cookie(r *http.Request, name string) string {
	all := r.CookiesNamed(name)
	if len(all) != 1 {
		return ""
	}
	return all[0].Value
}

func flowCookie(handle, secret string, seconds int) *http.Cookie {
	return &http.Cookie{Name: "__Host-flint-flow-" + digest(handle), Value: secret, Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Path: "/", MaxAge: seconds}
}

func (srv *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q, ok := parameters(r)
	if !ok {
		problem(w, 400, "invalid_request")
		return
	}
	srv.decide(w, r, true, func(tx *identity.Tx, live registry) (decision, error) {
		c := live[q.Get("client_id")]
		if c == nil || !c.Enabled || !slices.Contains(c.Redirects, q.Get("redirect_uri")) {
			return decision{}, identity.ErrInvalid
		}
		next, authErr := srv.parseAuth(q, c)
		if authErr != "" {
			return next.callback("error", authErr), nil
		}
		raw := cookie(r, identity.SessionCookie)
		sess, _, err := srv.s.Session(tx, raw)
		if err != nil && !errors.Is(err, identity.ErrUnauthorized) {
			return decision{}, err
		}
		if !next.current(sess, srv.s.Now()) || next.has("login") || next.has("select_account") {
			if next.has("none") {
				return next.callback("error", "login_required"), nil
			}
			next.Previous = identity.Key("session", raw)
			return srv.pause(tx, &next, "")
		}
		return srv.complete(tx, &next, c, sess, "", nil)
	})
}

// Re-evaluate the complete decision after a known guard conflict, including
// collisions during first allocation. Uncertain outcomes never re-enter it.
func (srv *Server) decide(w http.ResponseWriter, r *http.Request, redirect bool, op func(*identity.Tx, registry) (decision, error)) {
	for range 3 {
		tx, live, err := srv.begin(r.Context())
		if err != nil {
			break
		}
		d, err := op(tx, live)
		if err == nil {
			err = tx.Commit()
		}
		if errors.Is(err, identity.ErrConflict) {
			continue
		}
		if errors.Is(err, identity.ErrInvalid) || errors.Is(err, identity.ErrUnauthorized) {
			problem(w, 400, "invalid_request")
			return
		}
		if err != nil {
			break
		}
		d.respond(w, r, redirect)
		return
	}
	unavailable(w)
}

func (srv *Server) pause(tx *identity.Tx, f *flow, handle string) (decision, error) {
	var d decision
	tx.Before(f.Expires)
	if handle == "" {
		var err error
		handle, err = tx.Handle("flow")
		if err != nil {
			return d, err
		}
		secret := identity.Random()
		f.Browser = digest(secret)
		d.cookie = flowCookie(handle, secret, int(srv.s.FlowTTL.Seconds()))
		if err = tx.Create(identity.Key("flow", handle), f, f.Expires); err != nil {
			return d, err
		}
	} else if err := tx.Put(identity.Key("flow", handle), f, f.Expires); err != nil {
		return d, err
	}
	d.target = "/consent?flow=" + handle
	if f.Session == "" {
		d.target = "/login?flow=" + handle
		if f.has("select_account") {
			d.target += "&select=1"
		}
	}
	return d, nil
}

func (srv *Server) resume(w http.ResponseWriter, r *http.Request)  { srv.interact(w, r, false) }
func (srv *Server) consent(w http.ResponseWriter, r *http.Request) { srv.interact(w, r, true) }

func (srv *Server) interact(w http.ResponseWriter, r *http.Request, consent bool) {
	var req struct {
		Flow  string `json:"flow"`
		Allow *bool  `json:"allow"`
	}
	if r.Method == http.MethodPost {
		body, err := io.ReadAll(io.LimitReader(r.Body, 2049))
		if err != nil || len(body) > 2048 || !StrictJSON(body, &req) || (req.Allow != nil) != consent {
			problem(w, 400, "invalid_request")
			return
		}
	} else {
		req.Flow = r.URL.Query().Get("flow")
	}
	handle := req.Flow
	browser := cookie(r, flowCookie(handle, "", 0).Name)
	if len(handle) != 43 || browser == "" {
		problem(w, 400, "invalid_request")
		return
	}
	srv.decide(w, r, false, func(tx *identity.Tx, live registry) (decision, error) {
		var f flow
		found, err := tx.Get(identity.Key("flow", handle), &f)
		if err != nil {
			return decision{}, err
		}
		c := live[f.Client]
		now := srv.s.Now()
		if !found || f.Issuer != srv.s.Issuer || f.History != srv.s.History || !now.Before(f.Expires) ||
			f.Browser != digest(browser) || (f.Session != "") != consent || c == nil || !c.Enabled ||
			c.version != f.Version || !slices.Contains(c.Redirects, f.Redirect) {
			return decision{}, identity.ErrInvalid
		}
		tx.Before(f.Expires)
		sess, a, err := srv.s.Session(tx, cookie(r, identity.SessionCookie))
		if err != nil {
			return decision{}, err
		}
		if !f.current(sess, srv.s.Now()) || consent && f.Session != sess.ID ||
			!consent && (sess.ID == f.Previous || sess.AuthTime.Before(f.Start)) {
			return decision{}, identity.ErrInvalid
		}
		if r.Method == http.MethodGet {
			return decision{value: map[string]any{"client_id": c.ID, "client_name": c.Name, "email": a.Email, "claims": f.Claims, "scopes": f.Scopes}}, nil
		}
		return srv.complete(tx, &f, c, sess, handle, req.Allow)
	})
}

func (srv *Server) complete(tx *identity.Tx, f *flow, c *client, sess *identity.Session, handle string, allow *bool) (decision, error) {
	// max_age is inclusive and uses whole seconds. A longer maximum age
	// cannot extend the independently guarded absolute session deadline.
	if f.MaxAge != nil && *f.MaxAge > 0 && *f.MaxAge < int64(sess.Lifetime/time.Second) {
		tx.Before(sess.AuthTime.Truncate(time.Second).Add(time.Duration(*f.MaxAge+1) * time.Second))
	}
	k := identity.Key("consent", sess.AccountID, c.ID)
	var consented []string
	if _, err := tx.Get(k, &consented); err != nil {
		return decision{}, err
	}
	consented = identity.WithoutRetiredClaim(consented)
	if allow == nil && (f.has("consent") || !c.FirstParty && !subset(f.Claims, consented)) {
		if f.has("none") {
			return f.callback("error", "consent_required"), nil
		}
		f.Session = sess.ID
		return srv.pause(tx, f, handle)
	}
	var clear *http.Cookie
	if handle != "" {
		if err := tx.Delete(identity.Key("flow", handle)); err != nil {
			return decision{}, err
		}
		clear = flowCookie(handle, "", -1)
	}
	if allow != nil {
		if !*allow {
			d := f.callback("error", "access_denied")
			d.cookie = clear
			return d, nil
		}
		for _, name := range f.Claims {
			if !slices.Contains(consented, name) {
				consented = append(consented, name)
			}
		}
		if len(f.Claims) > 0 {
			if err := tx.Put(k, consented, time.Time{}); err != nil {
				return decision{}, err
			}
		}
	}
	sub, err := tx.Subject(sess.AccountID, c.sector, true)
	if err != nil {
		return decision{}, err
	}
	code, err := tx.Handle("code")
	if err != nil {
		return decision{}, err
	}
	g := grant{
		Issuer: f.Issuer, History: f.History, Client: c.ID, Account: sess.AccountID, Sector: c.sector, Subject: sub,
		Epoch: sess.Epoch, ClientEpoch: c.epoch, Scopes: f.Scopes, Claims: f.Claims, ConsentRequired: !c.FirstParty,
	}
	record := codeRecord{g, c.version, f.Redirect, f.Challenge, f.Nonce, sess.AuthTime, srv.s.Now().Add(srv.s.CodeTTL)}
	tx.Before(record.Expires)
	if err = tx.Create(identity.Key("code", code), record, record.Expires); err != nil {
		return decision{}, err
	}
	d := f.callback("code", code)
	d.cookie = clear
	return d, nil
}

func (live registry) ids() []string {
	ids := make([]string, 0, len(live))
	for name := range live {
		ids = append(ids, name)
	}
	slices.Sort(ids)
	return ids
}

// ClientIDsTx includes disabled registrations. Purge decisions also guard
// the live client directory in the deletion worker's transaction.
func (srv *Server) ClientIDsTx(tx *identity.Tx) ([]string, error) {
	_, live, err := srv.current(tx)
	if err != nil {
		return nil, err
	}
	return live.ids(), nil
}

func (srv *Server) consents(w http.ResponseWriter, r *http.Request) {
	cursor := ""
	results := []map[string]any{}
	retries := 0
	for {
		tx, live, err := srv.begin(r.Context())
		if err != nil {
			unavailable(w)
			return
		}
		_, acct, err := srv.s.Session(tx, cookie(r, identity.SessionCookie))
		if errors.Is(err, identity.ErrUnauthorized) {
			problem(w, 401, "unauthorized")
			return
		}
		if err != nil {
			unavailable(w)
			return
		}
		ids := live.ids()
		for len(ids) > 0 && ids[0] <= cursor {
			ids = ids[1:]
		}
		n := min(20, len(ids))
		offset := len(results)
		for _, id := range ids[:n] {
			var claims []string
			found, err := tx.Get(identity.Key("consent", acct.ID, id), &claims)
			if err != nil {
				unavailable(w)
				return
			}
			claims = identity.WithoutRetiredClaim(claims)
			if found && len(claims) != 0 {
				results = append(results, map[string]any{"client_id": id, "client_name": live[id].Name, "claims": claims})
			}
		}
		if err := tx.Commit(); errors.Is(err, identity.ErrConflict) && retries < 2 {
			results = results[:offset]
			retries++
			continue
		} else if err != nil {
			unavailable(w)
			return
		}
		retries = 0
		if len(ids) == n {
			break
		}
		cursor = ids[n-1]
	}
	reply(w, 200, map[string]any{"clients": results})
}
