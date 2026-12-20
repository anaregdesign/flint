package httpserver

import (
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/oidc"
)

func centerInput(r *http.Request, dst any) bool {
	b, err := io.ReadAll(r.Body)
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "{") && oidc.StrictJSON(b, dst)
}

func (h *server) registerCenter(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/support", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]string{"support_url": h.s.SupportURL})
	})
	mux.HandleFunc("GET /api/center", h.accountCenter)
	mux.HandleFunc("POST /api/accept-terms", h.accountCenter)
	mux.HandleFunc("POST /api/accepted-terms", h.accountCenter)
	mux.HandleFunc("POST /api/export", h.accountCenter)
	mux.HandleFunc("POST /api/request-deletion", h.accountCenter)
	mux.HandleFunc("POST /api/withdraw-claims", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			ClientID string   `json:"client_id"`
			Claims   []string `json:"claims"`
		}
		if !centerInput(r, &q) || len(q.Claims) == 0 {
			fail(w, identity.ErrInvalid)
			return
		}
		if err := h.s.WithdrawClaims(r.Context(), cookie(r), q.ClientID, q.Claims); err != nil {
			fail(w, err)
			return
		}
		reply(w, 200, struct{}{})
	})
	mux.HandleFunc("GET /api/admin/announcement", h.adminCenter)
	mux.HandleFunc("POST /api/admin/announcement", h.adminCenter)
	mux.HandleFunc("POST /api/admin/deletions/read", h.adminCenter)
	mux.HandleFunc("POST /api/admin/deletions", h.adminCenter)
}

func (h *server) accountCenter(w http.ResponseWriter, r *http.Request) {
	raw := cookie(r)
	var err error
	for range 3 {
		tx := h.s.Begin(r.Context())
		var result any = struct{}{}
		switch r.URL.Path {
		case "/api/center":
			result, err = tx.Center(raw)
		case "/api/accepted-terms":
			var q struct{ Account, Version string }
			if !centerInput(r, &q) {
				fail(w, identity.ErrInvalid)
				return
			}
			result, err = tx.AcceptedTerms(raw, q.Account, q.Version)
		case "/api/accept-terms":
			var q struct{ Account, Version, Language string }
			if !centerInput(r, &q) {
				fail(w, identity.ErrInvalid)
				return
			}
			err = tx.AcceptTerms(raw, q.Account, q.Version, q.Language)
		case "/api/export", "/api/request-deletion":
			var q struct{ Proof, Account string }
			if !centerInput(r, &q) {
				fail(w, identity.ErrInvalid)
				return
			}
			_, a, e := h.s.Session(tx, raw)
			if e != nil {
				fail(w, e)
				return
			}
			if q.Account != identity.AccountRef(a.ID) {
				fail(w, identity.ErrUnauthorized)
				return
			}
			if r.URL.Path == "/api/export" {
				result, err = tx.Export(raw, q.Proof)
			} else {
				result, err = tx.RequestDeletion(raw, q.Proof)
			}
		}
		if err == nil {
			err = tx.Commit()
		}
		if r.Method == http.MethodGet && errors.Is(err, identity.ErrConflict) {
			continue
		}
		if err != nil {
			break
		}
		if r.URL.Path == "/api/export" {
			w.Header().Set("Content-Disposition", `attachment; filename="account.json"`)
		}
		reply(w, 200, result)
		return
	}
	fail(w, err)
}

func (h *server) adminCenter(w http.ResponseWriter, r *http.Request) {
	var change struct {
		identity.CaseChange
		Proof string `json:"proof"`
	}
	var notice struct {
		identity.TermsView
		Proof string `json:"proof"`
	}
	var read struct{ Cursor string }
	var action, proof, actor, target string
	announcement := r.URL.Path == "/api/admin/announcement"
	switch {
	case r.Method == http.MethodHead:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	case r.URL.Path == "/api/admin/deletions/read":
		if !centerInput(r, &read) {
			fail(w, identity.ErrInvalid)
			return
		}
	case announcement && r.Method == http.MethodPost:
		if !centerInput(r, &notice) {
			fail(w, identity.ErrInvalid)
			return
		}
		proof, action, target = notice.Proof, "announcement", "announcement"
	case !announcement:
		if !centerInput(r, &change) {
			fail(w, identity.ErrInvalid)
			return
		}
		proof, action = change.Proof, "review-deletion"
	}
	ctx := r.Context()
	if action != "" {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if err := h.s.Limit(ctx, "admin-change", ip); err != nil {
			fail(w, err)
			return
		}
	}
	var err error
	for range 3 {
		tx := h.s.Begin(ctx)
		var admin *identity.Admin
		admin, err = h.s.Admin(tx, cookie(r))
		if err != nil {
			break
		}
		actor = admin.Actor()
		if action != "" {
			if err = admin.AuthorizeChange(proof); err != nil {
				break
			}
		}
		var result any
		switch {
		case action == "announcement":
			result, err = admin.SetNotice(notice.TermsView)
		case action == "review-deletion":
			result, err = admin.ReviewDeletion(change.CaseChange)
		case announcement:
			result, err = tx.Notice()
		default:
			var items []identity.DeletionCase
			var next string
			items, next, err = admin.Cases(read.Cursor)
			result = page{items, next}
		}
		if err == nil {
			err = tx.Commit()
		}
		if action == "" && errors.Is(err, identity.ErrConflict) {
			continue
		}
		if err != nil {
			break
		}
		reply(w, 200, result)
		return
	}
	if errors.Is(err, identity.ErrLate) {
		fail(w, identity.ErrUnavailable)
		return
	}
	if action != "" {
		h.recordFailure(ctx, actor, target, action, err)
	}
	fail(w, err)
}
