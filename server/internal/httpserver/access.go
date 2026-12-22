package httpserver

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
)

const externalCookie = "__Host-flint-external"

func (h *server) registerAccess(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/access-options", func(w http.ResponseWriter, r *http.Request) {
		var issuer string
		if p := h.s.ExternalOIDC; p != nil {
			issuer = p.Issuer()
		}
		reply(w, 200, map[string]any{"invitation_only": h.s.InvitationOnly, "external_issuer": issuer})
	})
	mux.HandleFunc("GET /api/access-status", func(w http.ResponseWriter, r *http.Request) {
		out, err := h.s.AccessStatus(r.Context(), cookie(r))
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, out)
	})
	for _, path := range []string{"admin/invite", "recovery-codes", "recover-by-code", "external/begin", "external/unlink"} {
		mux.HandleFunc("POST /api/"+path, func(w http.ResponseWriter, r *http.Request) {
			ip, _, _ := net.SplitHostPort(r.RemoteAddr)
			if err := h.s.Limit(r.Context(), path, ip); err != nil {
				fail(w, err)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil || len(body) > 4096 {
				fail(w, identity.ErrInvalid)
				return
			}
			result, err := h.accessAction(w, r, path, body)
			if err != nil {
				fail(w, err)
				return
			}
			reply(w, 200, result)
		})
	}
	mux.HandleFunc("GET /external/callback", h.externalCallback)
}

func (h *server) accessAction(w http.ResponseWriter, r *http.Request, path string, body []byte) (any, error) {
	ctx, raw := r.Context(), cookie(r)
	switch path {
	case "admin/invite":
		var in struct{ Email, Proof string }
		if !oidc.StrictJSON(body, &in) {
			return nil, identity.ErrInvalid
		}
		actor, err := h.s.Invite(ctx, raw, in.Proof, in.Email)
		if err != nil && !errors.Is(err, identity.ErrLate) {
			h.recordFailure(ctx, actor, "", "invite", err)
		}
		return struct{}{}, err
	case "recovery-codes":
		var in struct{ Action, Proof string }
		if !oidc.StrictJSON(body, &in) || (in.Action != "replace" && in.Action != "revoke") {
			return nil, identity.ErrInvalid
		}
		codes, err := h.s.ReplaceRecoveryCodes(ctx, raw, in.Proof, in.Action == "revoke")
		return map[string]any{"codes": codes}, err
	case "recover-by-code":
		var in struct{ Email, Code string }
		if !oidc.StrictJSON(body, &in) {
			return nil, identity.ErrInvalid
		}
		grant, err := h.s.RecoverByCode(ctx, in.Email, in.Code)
		return map[string]string{"grant": grant}, err
	case "external/begin":
		var in struct{ Action, Proof, Flow string }
		if !oidc.StrictJSON(body, &in) || (in.Action != "login" && in.Action != "link") {
			return nil, identity.ErrInvalid
		}
		out, err := h.s.BeginExternal(ctx, raw, in.Proof, in.Flow, in.Action == "link")
		if err != nil {
			return nil, err
		}
		setExternalCookie(w, out.Browser, int(h.s.FlowTTL.Seconds()))
		return map[string]string{"redirect": out.Redirect}, nil
	case "external/unlink":
		var in struct{ Proof string }
		if !oidc.StrictJSON(body, &in) {
			return nil, identity.ErrInvalid
		}
		if err := h.s.UnlinkExternal(ctx, raw, in.Proof); err != nil {
			return nil, err
		}
		session(w, "")
		return struct{}{}, nil
	}
	return nil, identity.ErrInvalid
}

func setExternalCookie(w http.ResponseWriter, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: externalCookie, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: seconds})
}

// Always strip provider parameters before rendering a page. The only
// continuation is a local route with an opaque, separately bound RP handle.
func (h *server) externalCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	failure := "/login?external=failed"
	p := h.s.ExternalOIDC
	q, err := url.ParseQuery(r.URL.RawQuery)
	browser := r.CookiesNamed(externalCookie)
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if p == nil || err != nil || len(browser) != 1 || len(q["state"]) != 1 || len(q["code"])+len(q["error"]) != 1 ||
		q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != p.Issuer()) || h.s.Limit(r.Context(), "external-callback", ip) != nil {
		http.Redirect(w, r, failure, http.StatusSeeOther)
		return
	}
	if q.Get("error") != "" {
		if flow, err := h.s.CancelExternal(r.Context(), cookie(r), browser[0].Value, q.Get("state")); err == nil {
			setExternalCookie(w, "", -1)
			if flow != "" {
				failure += "&flow=" + url.QueryEscape(flow)
			}
		}
		http.Redirect(w, r, failure, http.StatusSeeOther)
		return
	}
	out, err := h.s.FinishExternal(r.Context(), cookie(r), browser[0].Value, q.Get("state"), q.Get("code"))
	if errors.Is(err, identity.ErrAccepted) {
		// Consume the browser binding without declaring success or
		// repeating the external authorization code exchange.
		setExternalCookie(w, "", -1)
		http.Redirect(w, r, "/login?external=pending", http.StatusSeeOther)
		return
	}
	if err != nil {
		http.Redirect(w, r, failure, http.StatusSeeOther)
		return
	}
	setExternalCookie(w, "", -1)
	target := "/account/passkeys"
	if out.Session != "" {
		session(w, out.Session)
		target = "/account"
		if out.Flow != "" {
			target = "/login?external=done&flow=" + url.QueryEscape(out.Flow)
		}
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
