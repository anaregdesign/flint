package httpserver

import (
	"errors"
	"net"
	"net/http"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
)

// This boundary accepts only the restricted registration form. The owner
// always comes from the guarded session, including for administrators.
func (h *server) ownClients(w http.ResponseWriter, r *http.Request) {
	if h.clients == nil {
		fail(w, identity.ErrUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		fail(w, identity.ErrInvalid)
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		for range 4 {
			tx := h.s.Begin(ctx)
			_, a, err := h.s.Session(tx, cookie(r))
			if err != nil {
				fail(w, err)
				return
			}
			clients, err := h.clients.OwnClients(tx, a.ID)
			if err == nil {
				err = tx.Commit()
			}
			if errors.Is(err, identity.ErrConflict) {
				continue
			}
			if err != nil {
				fail(w, err)
				return
			}
			reply(w, http.StatusOK, map[string]any{"issuer": h.s.Issuer, "clients": clients})
			return
		}
		fail(w, identity.ErrConflict)
		return
	}

	var cmd oidc.OwnClientCommand
	if !centerInput(r, &cmd) {
		fail(w, identity.ErrInvalid)
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if err := h.s.Limit(ctx, "own-client-change", ip); err != nil {
		fail(w, err)
		return
	}
	tx := h.s.Begin(ctx)
	owner, err := tx.AuthorizeClientChange(cookie(r), cmd.Proof)
	if err != nil {
		fail(w, err)
		return
	}
	result, err := h.clients.OwnClient(tx, owner, cmd)
	if err == nil {
		err = tx.Audit(owner, result.Client.ClientID, auditAction(cmd.Action, true))
	}
	if err == nil {
		err = tx.Commit()
	}
	// Replaying even a known conflict could issue a different credential.
	// Unconfirmed writes and responses after the proof deadline stay secret.
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, result)
}
