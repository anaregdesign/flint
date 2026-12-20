package oidc

import (
	"net/http"
	"strings"

	"github.com/anaregdesign/flint/server/internal/identity"
)

// Fetch the private picture with the same bearer and live permission as
// UserInfo. A URL, the issuer cookie or a previously cached claim is not proof.
func (srv *Server) avatar(w http.ResponseWriter, r *http.Request) {
	scheme, raw, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(raw) != 43 || len(r.Header.Values("Authorization")) != 1 || r.URL.RawQuery != "" {
		invalidToken(w)
		return
	}
	tx, live, err := srv.begin(r.Context())
	if err != nil {
		unavailable(w)
		return
	}
	var token tokenRecord
	found, err := tx.Get(identity.Key("token", raw), &token)
	if err != nil {
		unavailable(w)
		return
	}
	if !found {
		invalidToken(w)
		return
	}
	claims, err := srv.disclose(tx, live, token)
	if err != nil || claims["picture"] != srv.s.Issuer+"/avatar" {
		invalidToken(w)
		return
	}
	var profile map[string]string
	if _, err = tx.Get(identity.Key("profile", token.Grant.Account), &profile); err != nil {
		unavailable(w)
		return
	}
	var png []byte
	found, err = tx.Get(identity.Key("avatar", token.Grant.Account), &png)
	if err != nil {
		unavailable(w)
		return
	}
	if profile["picture"] != "" || !found {
		invalidToken(w)
		return
	}
	if tx.Commit() != nil {
		unavailable(w)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(png)
}
