package httpserver

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/oidc"
)

func (h *server) registerPlatform(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/avatar", h.updateAvatar)
	mux.HandleFunc("GET /api/avatar", h.showAvatar)
	if h.s.ManagementToken != "" {
		for _, method := range []string{"GET", "POST"} {
			mux.Handle(method+" /operator/clients", protect(h.s.ManagementToken, http.HandlerFunc(h.manageClients)))
		}
	}
}
func (h *server) manageClients(w http.ResponseWriter, r *http.Request) {
	if h.clients == nil {
		fail(w, identity.ErrUnavailable)
		return
	}
	ctx := r.Context()
	tx := h.s.Begin(ctx)
	var out any
	var err error
	if r.Method == http.MethodGet {
		out, err = h.clients.AdminClients(tx)
	} else if r.Method == http.MethodPost {
		var cmd oidc.ClientCommand
		b, e := io.ReadAll(r.Body)
		if e != nil || !oidc.StrictJSON(b, &cmd) || cmd.Proof != "" {
			fail(w, identity.ErrInvalid)
			return
		}
		out, err = h.clients.AdminClient(ctx, tx, cmd)
		action := auditAction(cmd.Action, true)
		if err == nil {
			err = tx.Audit("operator", cmd.ClientID, action)
		}
		if err != nil {
			h.recordFailure(ctx, "operator", "", action, err)
		}
	} else {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, 200, out)
}

// Decode and re-encode rather than serving a submitted container or metadata.
func thumbnail(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > 160<<10 {
		return nil, identity.ErrInvalid
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (kind != "png" && kind != "jpeg") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
		return nil, identity.ErrInvalid
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, identity.ErrInvalid
	}
	side := min(cfg.Width, cfg.Height)
	size := min(side, 160)
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dst.Set(x, y, src.At((cfg.Width-side)/2+x*side/size, (cfg.Height-side)/2+y*side/size))
		}
	}
	var b bytes.Buffer
	if png.Encode(&b, dst) != nil || b.Len() > 120<<10 {
		return nil, identity.ErrInvalid
	}
	return b.Bytes(), nil
}

func (h *server) updateAvatar(w http.ResponseWriter, r *http.Request) {
	var change struct {
		Image  []byte `json:"image"`
		Remove bool   `json:"remove"`
	}
	if decode(r, &change) != nil || (len(change.Image) > 0) == change.Remove {
		fail(w, identity.ErrInvalid)
		return
	}
	tx := h.s.Begin(r.Context())
	_, a, err := h.s.Session(tx, cookie(r))
	if err != nil {
		fail(w, err)
		return
	}
	key := identity.Key("avatar", a.ID)
	if _, err = tx.Get(key, nil); err == nil {
		if change.Remove {
			err = tx.Delete(key)
		} else {
			var data []byte
			data, err = thumbnail(change.Image)
			if err == nil {
				err = tx.Put(key, data, time.Time{})
			}
		}
	}
	if err == nil {
		err = tx.Audit(a.ID, a.ID, "avatar")
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, 200, struct{}{})
}
func (h *server) showAvatar(w http.ResponseWriter, r *http.Request) {
	for range 3 {
		tx := h.s.Begin(r.Context())
		_, a, err := h.s.Session(tx, cookie(r))
		if err != nil {
			fail(w, err)
			return
		}
		var data []byte
		found, err := tx.Get(identity.Key("avatar", a.ID), &data)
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
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(data)
		return
	}
	fail(w, identity.ErrConflict)
}
