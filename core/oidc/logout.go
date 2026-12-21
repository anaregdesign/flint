package oidc

import (
	"crypto"
	"crypto/rsa"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

func (srv *Server) EventRoutes(tx *identity.Tx) (map[string]identity.EventRoute, error) {
	_, live, err := srv.current(tx)
	if err != nil {
		return nil, err
	}
	routes := make(map[string]identity.EventRoute)
	for id, c := range live {
		if c.Enabled {
			routes[id] = identity.EventRoute{EventsURI: c.EventsURI, BackchannelLogoutURI: c.BackchannelLogoutURI}
		}
	}
	return routes, nil
}

func (srv *Server) SignEvent(claims map[string]any) (string, error) {
	return srv.keys.signAs("secevent+jwt", claims)
}

func (srv *Server) SignLogout(clientID, subject, eventID string) (string, error) {
	if !identifier.MatchString(clientID) || subject == "" || eventID == "" {
		return "", identity.ErrInvalid
	}
	now := srv.s.Now()
	return srv.keys.signAs("logout+jwt", map[string]any{
		"iss": srv.s.Issuer, "aud": clientID, "sub": subject, "iat": now.Unix(), "exp": now.Add(srv.s.IDTokenTTL).Unix(), "jti": eventID,
		"events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": struct{}{}},
	})
}

// End-session confirmation is separate from ordinary local logout and
// revoking every login. The opaque handle never contains a bearer token.
type logoutPrompt struct {
	Client, Session, Redirect, State, History string
	Version                                   uint64
	Expires                                   time.Time
}

// An ordinary form can send Origin: null under no-referrer. Use the same
// explicit, same-origin CORS fetch as the Web UI. The destination only
// comes from the confirmed transaction, never the browser query string.
var confirmLogout = template.Must(template.New("logout").Parse(`<!doctype html>
<html lang="{{.Language}}"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Button}}</title>
<style nonce="{{.Nonce}}">
:root{font:1rem/1.6 system-ui,sans-serif;color-scheme:light dark}
main{max-width:26rem;margin:12vh auto;padding:1rem;overflow-wrap:anywhere}
button{font:inherit;padding:.6rem 1.2rem;border:none;border-radius:.5rem;background:#3056ba;color:white;cursor:pointer}
button:disabled{opacity:.6}a{margin-inline-start:1rem}
</style>
<main>
{{if .Origin}}<p><strong>{{.Warning}}</strong><br><bdi dir="ltr">{{.Origin}}</bdi></p>{{end}}
<h1><bdi>{{.Name}}</bdi></h1><p>{{.Question}}</p>
<form method="post" action="/end_session">
<input type="hidden" name="confirm" value="{{.Handle}}"><button type="submit" disabled>{{.Button}}</button>
<a href="/account">{{.Cancel}}</a></form><p role="alert" hidden>{{.Failed}}</p></main>
<script nonce="{{.Nonce}}">
const form = document.querySelector('form'), button = form.querySelector('button');
form.addEventListener('submit',async (event) => {
  event.preventDefault();
  if (button.disabled) return;
  button.disabled = true;
  try {
    const response = await fetch('/end_session', {
      method: 'POST', mode: 'cors', credentials: 'same-origin', redirect: 'error',
      headers: {Accept: 'application/json'}, body: new URLSearchParams(new FormData(form))
    });
    if (response.ok) {
      const result = await response.json();
      if (typeof result.redirect === 'string') { location.replace(result.redirect); return; }
    }
  } catch {}
  document.querySelector('[role=alert]').hidden = false;
});
button.disabled = false;
</script></html>`))

type logoutView struct {
	Language, Name, Handle, Question, Button, Cancel, Nonce, Failed string
	Origin, Warning                                                 string
}

func (srv *Server) logoutView(r *http.Request, c *client, handle string) logoutView {
	v := logoutView{Language: identity.Language(r.Context()), Name: c.Name, Handle: handle, Nonce: identity.Random()}
	if c.selfOwner != "" {
		v.Origin = redirectOrigin(c.Redirects[0])
	}
	switch v.Language {
	case "ja":
		v.Warning = "未確認のアプリです。登録されたログイン先を確認してください。"
		v.Failed = "ログアウトを確認できませんでした。アカウントで状態を確認してください。"
		v.Question, v.Button, v.Cancel = "このブラウザの共通 ID からログアウトし、このログインで各サービスに発行したトークンを無効にしますか？", "ログアウト", "キャンセル"
	case "es":
		v.Warning = "Aplicación no verificada. Comprueba el destino de inicio de sesión registrado."
		v.Failed = "No se pudo confirmar el cierre de sesión. Revisa tu cuenta."
		v.Question, v.Button, v.Cancel = "¿Cerrar la sesión de este navegador y revocar los tokens emitidos durante esta sesión?", "Cerrar sesión", "Cancelar"
	case "fr":
		v.Warning = "Application non vérifiée. Vérifiez la destination de connexion enregistrée."
		v.Failed = "La déconnexion n’a pas pu être confirmée. Vérifiez votre compte."
		v.Question, v.Button, v.Cancel = "Se déconnecter sur ce navigateur et révoquer les jetons émis pendant cette session ?", "Se déconnecter", "Annuler"
	default:
		v.Warning = "Unverified app. Check its registered sign-in destination."
		v.Failed = "Could not confirm sign-out. Check your account."
		v.Question, v.Button, v.Cancel = "Sign out of this browser and revoke tokens issued during this sign-in?", "Sign out", "Cancel"
	}
	return v
}

// A hint is never authority to sign out. A signed ID token can identify
// only this client and the subject of this browser's active account.
func (srv *Server) checkHint(tx *identity.Tx, raw string, c *client, session *identity.Session) error {
	a := parseAssertion(raw)
	if a == nil || jwtString(a.header["typ"]) != "JWT" || jwtString(a.payload["iss"]) != srv.s.Issuer ||
		jwtString(a.payload["aud"]) != c.ID || a.payload["at_hash"] == nil {
		return identity.ErrInvalid
	}
	for _, j := range srv.keys.public.Keys {
		if j.Kid != jwtString(a.header["kid"]) || rsa.VerifyPKCS1v15(j.rsaKey(), crypto.SHA256, a.hash[:], a.signature) != nil {
			continue
		}
		sub, err := tx.Subject(session.AccountID, false)
		if err != nil {
			return err
		}
		if sub != "" && sub == jwtString(a.payload["sub"]) {
			return nil
		}
	}
	return identity.ErrInvalid
}

func (srv *Server) endSession(w http.ResponseWriter, r *http.Request) {
	q, ok := parameters(r)
	if !ok {
		problem(w, 400, "invalid_request")
		return
	}
	if q.Has("confirm") {
		if r.Method != http.MethodPost || len(q) != 1 || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != srv.s.Issuer {
			problem(w, 400, "invalid_request")
			return
		}
		srv.decide(w, r, r.Header.Get("Accept") != "application/json", func(tx *identity.Tx, live registry) (decision, error) {
			return srv.finishLogout(tx, live, cookie(r, identity.SessionCookie), q.Get("confirm"))
		})
		return
	}
	tx, live, err := srv.begin(r.Context())
	if err != nil {
		unavailable(w)
		return
	}
	id := q.Get("client_id")
	if id == "" && !q.Has("client_id") {
		if hint := parseAssertion(q.Get("id_token_hint")); hint != nil {
			id = jwtString(hint.payload["aud"])
		}
	}
	c := live[id]
	target := q.Get("post_logout_redirect_uri")
	if c == nil || !c.Enabled || q.Has("post_logout_redirect_uri") && !slices.Contains(c.PostLogoutRedirectURIs, target) {
		problem(w, 400, "invalid_request")
		return
	}
	sess, _, err := srv.s.Session(tx, cookie(r, identity.SessionCookie))
	if err == nil && q.Has("id_token_hint") {
		err = srv.checkHint(tx, q.Get("id_token_hint"), c, sess)
	}
	if err == identity.ErrUnauthorized || err == identity.ErrInvalid {
		problem(w, 400, "invalid_request")
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	handle, err := tx.Handle("end")
	if err != nil {
		unavailable(w)
		return
	}
	prompt := logoutPrompt{c.ID, sess.ID, target, q.Get("state"), srv.s.History, c.version, srv.s.Now().Add(srv.s.FlowTTL)}
	tx.Before(prompt.Expires)
	if tx.Create(identity.Key("end", handle), prompt, prompt.Expires) != nil || tx.Commit() != nil {
		unavailable(w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	view := srv.logoutView(r, c, handle)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; connect-src 'self'; script-src 'nonce-"+view.Nonce+"'; style-src 'nonce-"+view.Nonce+"'")
	_ = confirmLogout.Execute(w, view)
}

func (srv *Server) finishLogout(tx *identity.Tx, live registry, raw, handle string) (decision, error) {
	key := identity.Key("end", handle)
	var prompt logoutPrompt
	ok, err := tx.Get(key, &prompt)
	if err != nil {
		return decision{}, err
	}
	c := live[prompt.Client]
	if !ok || c == nil || !c.Enabled || c.version != prompt.Version || prompt.History != srv.s.History ||
		!srv.s.Now().Before(prompt.Expires) || prompt.Redirect != "" && !slices.Contains(c.PostLogoutRedirectURIs, prompt.Redirect) {
		return decision{}, identity.ErrInvalid
	}
	session, _, err := srv.s.Session(tx, raw)
	if err != nil {
		return decision{}, err
	}
	if session.ID != prompt.Session {
		return decision{}, identity.ErrInvalid
	}
	tx.Before(prompt.Expires)
	if err = tx.Delete(key); err != nil {
		return decision{}, err
	}
	if err = tx.Delete(session.ID); err != nil {
		return decision{}, err
	}
	if err = tx.Create(identity.Key("ended", session.ID), true, session.AuthTime.Add(session.Lifetime)); err != nil {
		return decision{}, err
	}
	if err = tx.Audit(session.AccountID, session.AccountID, "end-session"); err != nil {
		return decision{}, err
	}
	target := prompt.Redirect
	if target == "" {
		target = "/"
	} else if prompt.State != "" {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + "state=" + url.QueryEscape(prompt.State)
	}
	clear := &http.Cookie{Name: identity.SessionCookie, MaxAge: -1, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	return decision{target: target, cookie: clear}, nil
}
