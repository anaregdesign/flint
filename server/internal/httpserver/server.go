// Package httpserver owns Flint's browser boundary and the same-origin SPA.
package httpserver

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
	"github.com/anaregdesign/flint/server/internal/metrics"
)

type Protocol interface {
	Register(*http.ServeMux)
	Ready(context.Context) error
}
type server struct {
	s        *identity.Service
	operator string
	clients  clientManager
	stats    *metrics.Counters
}

func New(s *identity.Service, protocol Protocol, webDir, operator, collector string) (http.Handler, error) {
	mux := http.NewServeMux()
	host, err := url.Parse(s.Issuer)
	if err != nil {
		return nil, err
	}
	stats := &metrics.Counters{}
	s.OnLogin = stats.Login
	s.OnLimited = stats.Limit
	manager, _ := protocol.(clientManager)
	h := &server{s: s, operator: operator, clients: manager, stats: stats}
	if protocol != nil {
		protocol.Register(mux)
	}
	h.register(mux)
	if err = spa(mux, webDir); err != nil {
		return nil, err
	}
	h.registerAdmin(mux)
	h.registerSelf(mux)
	mux.HandleFunc("GET /api/clients", h.ownClients)
	mux.HandleFunc("POST /api/clients", h.ownClients)
	h.registerAccess(mux)
	h.registerCenter(mux)
	h.registerPlatform(mux)
	s.OnProtocol = stats.Protocol
	mux.HandleFunc("GET /api/appearance", func(w http.ResponseWriter, r *http.Request) {
		tx := s.Begin(r.Context())
		settings, err := s.Appearance(tx)
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, http.StatusOK, settings)
	})
	mux.HandleFunc("GET /api/terms", func(w http.ResponseWriter, r *http.Request) {
		tx := s.Begin(r.Context())
		view, err := s.Terms(tx)
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, http.StatusOK, view.Terms)
	})
	mux.HandleFunc("GET /api/language", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]string{"language": identity.Language(r.Context())})
	})
	mux.Handle("GET /metrics", protect(collector, stats))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if e := s.Ready(r.Context()); e != nil {
			fail(w, e)
			return
		}
		if protocol != nil {
			if e := protocol.Ready(r.Context()); e != nil {
				fail(w, e)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stats.Observe()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" && r.Host != host.Host {
			http.Error(w, "unexpected host", http.StatusMisdirectedRequest)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if r.Method == http.MethodPost {
				kind, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if e != nil || kind != "application/json" || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != s.Issuer {
					http.Error(w, "forbidden", 403)
					return
				}
			} else if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", 405)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		h.serveRequest(w, r.WithContext(identity.WithLanguage(ctx, language(r))), mux)
	}), nil
}

var inlineScript = regexp.MustCompile(`(?is)<script\b[^>]*>(.*?)</script>`)

func spa(mux *http.ServeMux, dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		return errors.New("web bundle unavailable")
	}
	// Profile previews are explicit image loads. SPA navigation shares the
	// document policy, including its same-origin limit on all API requests.
	rules := "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; img-src 'self' https:; script-src 'self'"
	for _, match := range inlineScript.FindAllSubmatch(data, -1) {
		if len(match[1]) == 0 {
			continue
		}
		hash := sha256.Sum256(match[1])
		rules += " 'sha256-" + base64.StdEncoding.EncodeToString(hash[:]) + "'"
	}
	page := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", rules)
		_, _ = w.Write(data)
	}
	for _, route := range []string{"/{$}", "/login", "/signup", "/recovery", "/verify-email", "/consent", "/account", "/account/profile", "/account/passkeys", "/account/sessions", "/account/apps", "/account/clients", "/logout", "/setup", "/admin", "/admin/users", "/admin/users/{id}", "/admin/clients", "/admin/administrators", "/admin/audit", "/admin/system", "/admin/appearance", "/admin/mail", "/admin/smtp", "/admin/terms", "/admin/keys"} {
		mux.HandleFunc("GET "+route, page)
	}
	file := func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if !filepath.IsLocal(name) || name != filepath.ToSlash(filepath.Clean(name)) ||
			(name != "favicon.svg" && (!strings.HasPrefix(name, "assets/") || strings.Count(name, "/") != 1)) {
			http.NotFound(w, r)
			return
		}
		f, err := os.OpenInRoot(dir, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeContent(w, r, name, info.ModTime(), f)
	}
	mux.HandleFunc("GET /assets/", file)
	mux.HandleFunc("GET /favicon.svg", file)
	return nil
}
func protect(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte("Bearer "+token), []byte(r.Header.Get("Authorization"))) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		return identity.ErrInvalid
	}
	return nil
}
func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, err error) {
	if accepted(w, err) {
		return
	}
	status, code := 503, "unavailable"
	switch {
	case errors.Is(err, identity.ErrInvalid):
		status, code = 400, "invalid_request"
	case errors.Is(err, identity.ErrUnauthorized):
		status, code = 401, "unauthorized"
	case errors.Is(err, identity.ErrForbidden):
		status, code = 403, "forbidden"
	case errors.Is(err, identity.ErrConflict):
		status, code = 409, "conflict"
	case errors.Is(err, identity.ErrSignupPaused):
		status, code = 503, "signup_paused"
	case errors.Is(err, identity.ErrLimited):
		status, code = 429, "rate_limited"
	}
	reply(w, status, map[string]string{"error": code})
}
func cookie(r *http.Request) string {
	if all := r.CookiesNamed(identity.SessionCookie); len(all) == 1 {
		return all[0].Value
	}
	return ""
}
func session(w http.ResponseWriter, raw string) {
	c := &http.Cookie{Name: identity.SessionCookie, Value: raw, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	if raw == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}
func (h *server) register(mux *http.ServeMux) {
	mux.Handle("POST /operator/operation", protect(h.operator, http.HandlerFunc(h.operation)))
	mux.HandleFunc("POST /api/operation", h.operation)
	mux.Handle("POST /operator", protect(h.operator, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input identity.OperatorRequest
		if err := decode(r, &input); err != nil {
			fail(w, err)
			return
		}
		out, err := h.s.Operator(r.Context(), input)
		if errors.Is(err, identity.ErrLate) {
			fail(w, identity.ErrUnavailable)
			return
		}
		if err != nil {
			switch input.Action {
			case "bootstrap", "recover-admin", "recover-protected", "suspend", "reinstate", "delete":
				h.recordFailure(r.Context(), "operator", "", input.Action, err)
			}
			fail(w, err)
			return
		}
		reply(w, 200, out)
	})))
	mux.HandleFunc("GET /api/account", func(w http.ResponseWriter, r *http.Request) {
		out, err := h.s.Self(r.Context(), cookie(r))
		if err != nil {
			fail(w, err)
			return
		}
		out.ID = identity.AccountRef(out.ID)
		reply(w, 200, out)
	})
	for _, path := range []string{"signup", "recovery", "verify", "email", "passkeys/begin", "passkeys/finish", "passkeys/remove", "profile", "withdraw", "logout"} {
		mux.HandleFunc("POST /api/"+path, func(w http.ResponseWriter, r *http.Request) {
			result, err := h.action(w, r, path)
			if err != nil {
				fail(w, err)
				return
			}
			if result == nil {
				result = struct{}{}
			}
			reply(w, 200, result)
		})
	}
}

type payload struct {
	Email, Proof, Purpose, Token, ID string
	ClientID                         string `json:"client_id"`
	Profile                          map[string]string
}

func (h *server) action(w http.ResponseWriter, r *http.Request, path string) (any, error) {
	ceremony := path == "passkeys/begin" || path == "passkeys/finish"
	var p payload
	if !ceremony {
		if err := decode(r, &p); err != nil {
			return nil, err
		}
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	ctx, raw := r.Context(), cookie(r)
	if path == "signup" || path == "recovery" || path == "verify" || strings.HasPrefix(path, "passkeys/") {
		if err := h.s.Limit(ctx, path, ip); err != nil {
			return nil, err
		}
	}
	if ceremony {
		return h.passkey(w, r, path, raw)
	}
	switch path {
	case "signup", "recovery", "email":
		return nil, h.s.RequestLink(ctx, path, p.Email, raw, p.Proof)
	case "verify":
		grant, err := h.s.Verify(ctx, p.Purpose, p.Token)
		if grant == "" {
			return nil, err
		}
		return map[string]string{"grant": grant}, err
	case "passkeys/remove":
		return nil, h.s.RemoveKey(ctx, raw, p.Proof, p.ID)
	case "profile":
		if p.Profile == nil {
			return nil, identity.ErrInvalid
		}
		return nil, h.s.EditProfile(ctx, raw, p.Profile)
	case "withdraw":
		return nil, h.s.Withdraw(ctx, raw, p.ClientID)
	case "logout":
		if err := h.s.Logout(ctx, raw); err != nil {
			return nil, err
		}
		session(w, "")
		return nil, nil
	}
	return nil, identity.ErrInvalid
}

func (h *server) passkey(w http.ResponseWriter, r *http.Request, path, raw string) (any, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, identity.ErrInvalid
	}
	if path == "passkeys/begin" {
		var p struct {
			Mode, Grant, Proof string
		}
		if !oidc.StrictJSON(body, &p) {
			return nil, identity.ErrInvalid
		}
		return h.s.BeginPasskey(r.Context(), p.Mode, raw, p.Grant, p.Proof)
	}
	var p struct {
		Challenge  string
		Credential json.RawMessage
		Initial    *struct {
			Locale, Zoneinfo any
		} `json:"initial_profile"`
	}
	if !oidc.StrictJSON(body, &p) {
		return nil, identity.ErrInvalid
	}
	var initial *identity.InitialProfile
	if p.Initial != nil {
		initial = &identity.InitialProfile{}
		initial.Locale, _ = p.Initial.Locale.(string)
		initial.Zoneinfo, _ = p.Initial.Zoneinfo.(string)
	}
	out, err := h.s.FinishPasskey(r.Context(), raw, p.Challenge, p.Credential, initial)
	if err != nil {
		return nil, err
	}
	if out.Session != "" {
		session(w, out.Session)
	}
	if out.Proof != "" {
		return map[string]string{"proof": out.Proof}, nil
	}
	return nil, nil
}

func CheckAssets(dir string) error { return spa(http.NewServeMux(), dir) }
