package httpserver

import (
	"io"
	"net/http"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/oidc"
)

func (h *server) registerSelf(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/security", h.security)
}

func (h *server) security(w http.ResponseWriter, r *http.Request) {
	var request struct {
		identity.SecurityChange
		Cursor string
	}
	body, err := io.ReadAll(r.Body)
	if err != nil || !oidc.StrictJSON(body, &request) {
		fail(w, identity.ErrInvalid)
		return
	}
	raw := cookie(r)
	switch request.Action {
	case "sessions":
		if request.ID != "" || request.Label != nil || request.Proof != "" {
			fail(w, identity.ErrInvalid)
			return
		}
		page, err := h.s.Sessions(r.Context(), raw, request.Cursor)
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, http.StatusOK, page)
		return
	case "revoke-session", "revoke-all", "lost-key", "label-key", "lock-recovery", "unlock-recovery":
		if request.Cursor != "" {
			fail(w, identity.ErrInvalid)
			return
		}
	default:
		fail(w, identity.ErrInvalid)
		return
	}
	if err = h.s.ChangeSecurity(r.Context(), raw, request.SecurityChange); err != nil {
		fail(w, err)
		return
	}
	if request.Action == "revoke-all" || request.Action == "lost-key" {
		session(w, "")
	}
	reply(w, http.StatusOK, struct{}{})
}
