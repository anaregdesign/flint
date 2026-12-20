package oidc

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestAvatarUsesCurrentPictureGrant(t *testing.T) {
	f := setup(t)
	f.doc.Revision++
	f.doc.Clients[0].Claims = []string{"picture", "nickname"}
	f.handler = f.open()
	q := f.params("blog")
	q.Set("scope", "openid profile")
	raw := f.token("blog", f.approveCode(q))
	picture := func(token string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest("GET", "/avatar", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: "first"})
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, req)
		if w.Code != status || (w.Header().Get("Content-Type") == "image/png") != (status == 200) {
			t.Fatalf("unexpected avatar status %d", w.Code)
		}
		return w.Body.Bytes()
	}
	picture(raw, 401)
	var payload bytes.Buffer
	must(t, png.Encode(&payload, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	tx := f.s.Begin(t.Context())
	must(t, tx.Create(identity.Key("avatar", "a"), payload.Bytes(), time.Time{}))
	must(t, tx.Commit())
	if data(t, f.info(raw), 200)["picture"] != issuer+"/avatar" || !bytes.Equal(payload.Bytes(), picture(raw, 200)) {
		t.Fatal("missing authorized PNG")
	}
	picture("", 401)
	picture(f.token("blog", f.code("blog", "openid")), 401)
	picture(f.token("social", f.code("social", "openid")), 401)
	setURL := func(uri string) {
		t.Helper()
		tx := f.s.Begin(t.Context())
		k := identity.Key("profile", "a")
		var p map[string]string
		_, err := tx.Get(k, &p)
		must(t, err)
		if uri == "" {
			delete(p, "picture")
		} else {
			p["picture"] = uri
		}
		must(t, tx.Put(k, p, time.Time{}))
		must(t, tx.Commit())
	}
	for _, uri := range []string{"https://images.example/profile.png", issuer + "/avatar"} {
		setURL(uri)
		if data(t, f.info(raw), 200)["picture"] != uri {
			t.Fatal("profile URL should take precedence")
		}
		picture(raw, 401)
	}
	setURL("")
	picture(raw, 200)
	must(t, f.s.WithdrawClaims(t.Context(), "first", "blog", []string{"picture"}))
	picture(raw, 401)
	if len(data(t, f.info(raw), 200)) != 1 {
		t.Fatal("old grant retained personal fields")
	}
	q.Set("prompt", "none")
	if location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query().Get("error") != "consent_required" {
		t.Fatal("silent picture reauthorization")
	}
	q.Del("prompt")
	renewed := f.token("blog", f.approveCode(q))
	picture(raw, 401)
	picture(renewed, 200)
	must(t, f.s.Withdraw(t.Context(), "first", "blog"))
	picture(renewed, 401)
}
