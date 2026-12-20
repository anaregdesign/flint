package httpserver

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/oidc"
	"github.com/anaregdesign/flint/server/internal/teststore"
)

func TestAvatarValidation(t *testing.T) {
	var input bytes.Buffer
	if err := png.Encode(&input, image.NewRGBA(image.Rect(0, 0, 191, 231))); err != nil {
		t.Fatal(err)
	}
	data, err := thumbnail(append(input.Bytes(), []byte("private metadata")...))
	if err != nil || bytes.Contains(data, []byte("private metadata")) {
		t.Fatal("invalid output")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 160 || cfg.Height != 160 {
		t.Fatal(cfg, err)
	}
	if _, err := thumbnail([]byte("<svg/>")); err == nil {
		t.Fatal("accepted non-raster image")
	}
}

type managerFixture struct{}

func (managerFixture) AdminClients(*identity.Tx) (oidc.ClientOverview, error) {
	return oidc.ClientOverview{}, nil
}
func (managerFixture) AdminClient(_ context.Context, _ *identity.Tx, cmd oidc.ClientCommand) (oidc.ClientResult, error) {
	if cmd.Action != "create" || cmd.ClientID != "blog" {
		return oidc.ClientResult{}, identity.ErrInvalid
	}
	return oidc.ClientResult{ClientSecret: "test-value"}, nil
}
func TestManagementIsolation(t *testing.T) {
	h := server{s: &identity.Service{Store: teststore.New(), ManagementToken: "management", Now: time.Now, ReceiptTTL: time.Hour, AuditTTL: time.Hour}, clients: managerFixture{}}
	mux := http.NewServeMux()
	h.registerPlatform(mux)
	for _, tt := range []struct {
		token, origin string
		status        int
	}{{"operator", "", 403}, {"management", "https://issuer.example", 403}, {"management", "", 200}} {
		req := httptest.NewRequest("POST", "/operator/clients", strings.NewReader(`{"action":"create","client_id":"blog"}`))
		req.Header.Set("Authorization", "Bearer "+tt.token)
		if tt.origin != "" {
			req.Header.Set("Origin", tt.origin)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != tt.status || strings.Contains(w.Body.String(), "test-value") != (tt.status == 200) {
			t.Fatal(w.Code)
		}
	}
}
