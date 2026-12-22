package httpserver

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"regexp"

	"github.com/anaregdesign/flint/core/identity"
)

var operationKey = regexp.MustCompile("^[a-zA-Z0-9_-]{16,64}$")

// Bind the client idempotency key to an authenticated scope. Anonymous
// endpoints never provide a result lookup, including to a logged-in browser.
func scope(r *http.Request) string {
	switch r.URL.Path {
	case "/operator", "/operator/operation":
		return "operator"
	case "/api/signup", "/api/recovery":
		return "public"
	}
	if sid := cookie(r); sid != "" {
		return identity.Key("session", sid)
	}
	return "anonymous"
}

type operationWriter struct {
	http.ResponseWriter
	s                *identity.Service
	r                *http.Request
	operation        *identity.Request
	sent, suppressed bool
}

func (w *operationWriter) WriteHeader(status int) {
	if w.sent {
		return
	}
	w.sent = true
	if err := w.s.FinishRequest(w.r.Context()); err != nil && status < 400 {
		w.suppressed = true
		for _, key := range []string{"Set-Cookie", "Location", "Content-Length", "Content-Type"} {
			w.Header().Del(key)
		}
		status = http.StatusServiceUnavailable
	}
	if op := w.operation; op.Status != "" {
		w.Header().Set("Flint-Operation-Status", op.Status)
		if a := scope(w.r); a != "anonymous" && a != "public" {
			w.Header().Set("Idempotency-Key", op.Key)
			if op.Receipt != "" {
				w.Header().Set("Flint-Operation-Receipt", op.Receipt)
			}
		}
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *operationWriter) Write(b []byte) (int, error) {
	if !w.sent {
		w.WriteHeader(http.StatusOK)
	}
	if w.suppressed {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}
func (h *server) serveRequest(w http.ResponseWriter, r *http.Request, handler http.Handler) {
	if h.s.Commands == nil || r.Method != http.MethodPost && r.URL.Path != "/external/callback" {
		handler.ServeHTTP(w, r)
		return
	}
	id := r.Header.Get("Idempotency-Key")
	if keys := r.Header.Values("Idempotency-Key"); len(keys) > 1 || len(keys) == 1 && !operationKey.MatchString(id) {
		fail(w, identity.ErrInvalid)
		return
	}
	ctx, op := h.s.WithRequest(r.Context(), scope(r), id)
	r = r.WithContext(ctx)
	out := &operationWriter{ResponseWriter: w, s: h.s, r: r, operation: op}
	handler.ServeHTTP(out, r)
	if !out.sent {
		out.WriteHeader(http.StatusOK)
	}
}

func (h *server) operation(w http.ResponseWriter, r *http.Request) {
	receipt := r.Header.Get("Flint-Operation-Receipt")
	if !operationKey.MatchString(r.Header.Get("Idempotency-Key")) || len(r.Header.Values("Flint-Operation-Receipt")) != 1 || !operationKey.MatchString(receipt) {
		fail(w, identity.ErrInvalid)
		return
	}
	ctx, req := h.s.WithRequest(r.Context(), scope(r), r.Header.Get("Idempotency-Key"))
	tx := h.s.Begin(ctx)
	if r.URL.Path != "/operator/operation" {
		if _, _, err := h.s.Session(tx, cookie(r)); err != nil {
			fail(w, err)
			return
		}
	}
	var op identity.Operation
	ok, err := tx.Get(req.ID, &op)
	if err == nil {
		err = tx.CheckOnly()
	}
	if err != nil {
		fail(w, err)
		return
	}
	status := "unknown"
	if ok && subtle.ConstantTimeCompare([]byte(receipt), []byte(identity.Key("result", op.Digest, op.Publication))) == 1 {
		status = op.Status()
	}
	reply(w, http.StatusOK, map[string]string{"status": status})
}

func accepted(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, identity.ErrAccepted) {
		return false
	}
	reply(w, http.StatusAccepted, map[string]string{"status": "accepted"})
	return true
}
