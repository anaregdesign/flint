package oidc

import (
	"encoding/json"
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

	"github.com/anaregdesign/flint/core/identity"
)

// A pending transaction is bound to a different cookie from the login session.
// Visiting an email link in another browser cannot transfer the transaction.
type flow struct {
	Generation                                                 identity.ConnectionGeneration
	Issuer, History, Client, Redirect, Challenge, Nonce, State string
	Version                                                    uint64
	Scopes, Claims, Prompts                                    []string
	MaxAge                                                     *int64
	Start, Expires                                             time.Time
	Browser, Previous, Session                                 string
	Resource                                                   string
	ResourceVersion                                            uint64
}

type grant struct {
	Issuer, History, Client, Account, Subject string
	Epoch, ClientEpoch                        uint64
	Scopes, Claims                            []string
	Generation                                identity.ConnectionGeneration
	Session, Resource, Family                 string
	ResourceVersion, ClientVersion            uint64
	CheckRecovery                             bool
	Deadline                                  time.Time
}

type codeRecord struct {
	Confirmed                  bool
	Grant                      grant
	Version                    uint64
	Redirect, Challenge, Nonce string
	AuthTime, Expires          time.Time
}

type decision struct {
	target string
	cookie *http.Cookie
	value  any
	failed bool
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
	return decision{target: f.Redirect + sep + p.Encode(), failed: field == "error"}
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
	if !c.permits(f.Scopes) {
		return f, "invalid_scope"
	}
	if slices.Contains(f.Scopes, "api") {
		if q.Get("resource") != srv.resourceURI(c.ResourceClientID) {
			return f, "invalid_target"
		}
		// API grants cannot be redeemed at UserInfo or expose personal claims.
		if slices.Contains(f.Scopes, "email") || slices.Contains(f.Scopes, "profile") {
			return f, "invalid_scope"
		}
		f.Resource = c.ResourceClientID
	} else if q.Has("resource") {
		return f, "invalid_target"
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
	start := time.Now()
	q, ok := parameters(r)
	if !ok {
		problem(w, 400, "invalid_request")
		return
	}
	var clientID string
	var failed bool
	done := srv.decide(w, r, true, func(tx *identity.Tx, live registry) (decision, error) {
		c := live[q.Get("client_id")]
		if c == nil {
			return decision{}, identity.ErrInvalid
		}
		clientID = c.ID
		if !c.Enabled || !slices.Contains(c.Redirects, q.Get("redirect_uri")) {
			return decision{}, identity.ErrInvalid
		}
		next, authErr := srv.parseAuth(q, c)
		if authErr == "" && next.Resource != "" {
			target := live[next.Resource]
			if !c.canTarget(target) {
				authErr = "invalid_target"
			} else {
				next.ResourceVersion = target.version
			}
		}
		failed = authErr != ""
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
				failed = true
				return next.callback("error", "login_required"), nil
			}
			next.Previous = identity.Key("session", raw)
			return srv.pause(tx, &next, "")
		}
		d, err := srv.complete(tx, &next, c, sess, "", nil)
		failed = d.failed
		return d, err
	})
	if clientID != "" {
		srv.s.ObserveProtocol(clientID, "authorize", done && !failed, start)
	}
}

// Re-evaluate the complete decision after a known guard conflict, including
// collisions during first allocation. Uncertain outcomes never re-enter it.
func (srv *Server) decide(w http.ResponseWriter, r *http.Request, redirect bool, op func(*identity.Tx, registry) (decision, error)) bool {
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
			return false
		}
		if err != nil {
			break
		}
		d.respond(w, r, redirect)
		return true
	}
	unavailable(w)
	return false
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

// pending checks the browser's separate transaction cookie even before
// sign-in. Original redirect and client version remain pinned throughout.
func (srv *Server) pending(tx *identity.Tx, live registry, handle, browser string) (flow, *client, error) {
	var f flow
	found, err := tx.Get(identity.Key("flow", handle), &f)
	if err != nil {
		return flow{}, nil, err
	}
	c := live[f.Client]
	if !found || f.Issuer != srv.s.Issuer || f.History != srv.s.History ||
		!srv.s.Now().Before(f.Expires) || f.Browser != digest(browser) || c == nil || !c.Enabled ||
		f.Resource != "" && (!c.canTarget(live[f.Resource]) || live[f.Resource].version != f.ResourceVersion) ||
		c.version != f.Version || !slices.Contains(c.Redirects, f.Redirect) {
		return flow{}, nil, identity.ErrInvalid
	}
	tx.Before(f.Expires)
	return f, c, nil
}

// Only project an exact registered callback already validated by the registry.
// Its path and query stay off unauthenticated and connection-list views.
func redirectOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (srv *Server) requester(w http.ResponseWriter, r *http.Request) {
	q, ok := parameters(r)
	handle := q.Get("flow")
	browser := cookie(r, flowCookie(handle, "", 0).Name)
	if !ok || len(q) != 1 || len(handle) != 43 || browser == "" {
		problem(w, 400, "invalid_request")
		return
	}
	srv.decide(w, r, false, func(tx *identity.Tx, live registry) (decision, error) {
		f, c, err := srv.pending(tx, live, handle, browser)
		if err != nil {
			return decision{}, err
		}
		origin := redirectOrigin(f.Redirect)
		if origin == "" {
			return decision{}, identity.ErrInvalid
		}
		return decision{value: map[string]any{
			"client_id": c.ID, "client_name": c.Name, "self_service": c.selfOwner != "",
			"redirect_origin": origin,
		}}, nil
	})
}

func (srv *Server) resume(w http.ResponseWriter, r *http.Request)  { srv.interact(w, r, false) }
func (srv *Server) consent(w http.ResponseWriter, r *http.Request) { srv.interact(w, r, true) }

// Omission approves all requested claims. An empty list authorizes only
// the subject. Never treat null as approval.
type selectedClaims []string

func (selected *selectedClaims) UnmarshalJSON(data []byte) error {
	var names []string
	if json.Unmarshal(data, &names) != nil || names == nil {
		return identity.ErrInvalid
	}
	*selected = names
	return nil
}

func (srv *Server) interact(w http.ResponseWriter, r *http.Request, consent bool) {
	var req struct {
		Flow   string         `json:"flow"`
		Allow  *bool          `json:"allow"`
		Claims selectedClaims `json:"claims"`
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
		f, c, err := srv.pending(tx, live, handle, browser)
		if err != nil {
			return decision{}, err
		}
		if (f.Session != "") != consent {
			return decision{}, identity.ErrInvalid
		}
		sess, a, err := srv.s.Session(tx, cookie(r, identity.SessionCookie))
		if err != nil {
			return decision{}, err
		}
		if !f.current(sess, srv.s.Now()) || consent && f.Session != sess.ID ||
			!consent && (sess.ID == f.Previous || sess.AuthTime.Before(f.Start)) {
			return decision{}, identity.ErrInvalid
		}
		if r.Method == http.MethodGet {
			connection, err := tx.Connection(sess.AccountID, c.ID)
			if err != nil {
				return decision{}, err
			}
			if connection.Generation() != f.Generation {
				return decision{}, identity.ErrInvalid
			}
			view := map[string]any{
				"client_id": c.ID, "client_name": c.Name, "self_service": c.selfOwner != "",
				"redirect_uri": f.Redirect, "email": a.Email, "claims": f.Claims, "scopes": f.Scopes,
			}
			need, err := tx.NeedsTerms(sess.AccountID)
			if err != nil {
				return decision{}, err
			}
			if need {
				view["terms_required"] = true
				view["terms_account"] = identity.AccountRef(a.ID)
			}
			if f.Resource != "" {
				view["resource"] = f.Resource
			}
			return decision{value: view}, nil
		}
		if req.Claims != nil {
			if req.Allow == nil || !*req.Allow || !subset(req.Claims, f.Claims) {
				return decision{}, identity.ErrInvalid
			}
			for i, name := range req.Claims {
				if slices.Contains(req.Claims[:i], name) {
					return decision{}, identity.ErrInvalid
				}
			}
			f.Claims = req.Claims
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
	connection, err := tx.Connection(sess.AccountID, c.ID)
	if err != nil {
		return decision{}, err
	}
	if allow != nil && f.Generation != connection.Generation() {
		return decision{}, identity.ErrInvalid
	}
	need, err := tx.NeedsTerms(sess.AccountID)
	if err != nil {
		return decision{}, err
	}
	if need && allow != nil && *allow {
		return decision{}, identity.ErrInvalid
	}
	if allow == nil && (need || f.Resource != "" || slices.Contains(f.Scopes, "offline_access") || f.has("consent") || connection.NeedsApproval(f.Claims)) {
		f.Generation = connection.Generation()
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
	if allow != nil && !*allow {
		d := f.callback("error", "access_denied")
		d.cookie = clear
		return d, nil
	}
	sub, err := tx.Subject(sess.AccountID, true)
	if err != nil {
		return decision{}, err
	}
	code, err := tx.Handle("code")
	if err != nil {
		return decision{}, err
	}
	g := grant{
		Issuer: f.Issuer, History: f.History, Client: c.ID, Account: sess.AccountID, Subject: sub,
		Epoch: sess.Epoch, ClientEpoch: c.epoch, Scopes: f.Scopes, Claims: f.Claims, Generation: connection.Generation(),
		Resource: f.Resource, ResourceVersion: f.ResourceVersion, ClientVersion: c.version,
		Session: sess.ID, Deadline: sess.AuthTime.Add(sess.Lifetime), CheckRecovery: c.CheckRecovery,
	}
	record := codeRecord{
		Grant: g, Confirmed: allow != nil, Version: c.version, Redirect: f.Redirect, Challenge: f.Challenge,
		Nonce: f.Nonce, AuthTime: sess.AuthTime, Expires: srv.s.Now().Add(srv.s.CodeTTL),
	}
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
			connection, err := tx.Connection(acct.ID, id)
			if err != nil {
				unavailable(w)
				return
			}
			if connection.Connected {
				item := map[string]any{"client_id": id, "client_name": live[id].Name, "claims": connection.Claims}
				if c := live[id]; c.selfOwner != "" {
					item["self_service"] = true
					item["redirect_origin"] = redirectOrigin(c.Redirects[0])
				}
				if u := live[id].ManagementURI; u != "" {
					item["management_uri"] = u
				}
				if u := live[id].SupportURI; u != "" {
					item["support_uri"] = u
				}
				results = append(results, item)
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

func (srv *Server) disconnect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID string `json:"client_id"`
		Proof    string `json:"proof"`
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2049))
	if err != nil || len(body) > 2048 || !StrictJSON(body, &req) || !identifier.MatchString(req.ClientID) || req.Proof == "" {
		problem(w, 400, "invalid_request")
		return
	}
	tx, live, err := srv.begin(r.Context())
	if err != nil {
		unavailable(w)
		return
	}
	if live[req.ClientID] == nil {
		problem(w, 400, "invalid_request")
		return
	}
	if err = tx.Disconnect(cookie(r, identity.SessionCookie), req.Proof, req.ClientID); err == nil {
		err = tx.Commit()
	}
	switch {
	case err == nil:
		reply(w, 200, struct{}{})
	case errors.Is(err, identity.ErrUnauthorized):
		problem(w, 401, "unauthorized")
	case errors.Is(err, identity.ErrInvalid):
		problem(w, 400, "invalid_request")
	case errors.Is(err, identity.ErrConflict):
		problem(w, 409, "conflict")
	default:
		unavailable(w)
	}
}
