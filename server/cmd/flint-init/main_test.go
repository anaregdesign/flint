package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
	"github.com/anaregdesign/flint/core/teststore"
	"github.com/anaregdesign/flint/server/internal/config"
)

func TestRejectArguments(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"flint-init", "private"}
	if err := run(); err == nil || !strings.Contains(err.Error(), "arguments") || strings.Contains(err.Error(), "private") {
		t.Fatal("argument accepted or disclosed")
	}
}

func TestOfflineInitAndCheckpointFence(t *testing.T) {
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(v any) string {
		p := filepath.Join(t.TempDir(), "source")
		data, err := json.Marshal(v)
		must(err)
		must(os.WriteFile(p, data, 0600))
		return p
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	must(err)
	c := config.Bootstrap{AuditTTL: time.Hour}
	c.ClientsFile = write(map[string]any{"revision": 1, "clients": []any{}})
	c.KeysFile = write(map[string]any{"revision": 1, "active_kid": "a", "keys": []map[string]string{{"kid": "a", "pem": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}}})
	c.DataKey = bytes.Repeat([]byte{3}, 32)
	c.Issuer, c.History = "https://id.example", "one"
	c.IDTokenTTL, c.ReceiptTTL = time.Minute, time.Hour
	store, err := identity.SealStore(teststore.New(), c.DataKey)
	must(err)
	must(initialize(ctx, c, store))
	replica := func() *identity.Service {
		s := &identity.Service{CommandMode: true, Store: store, Issuer: c.Issuer, History: c.History, IDTokenTTL: c.IDTokenTTL, Now: time.Now}
		must(s.OpenReplica(ctx))
		_, err := oidc.OpenReplica(ctx, s, c.ClientsFile, c.KeysFile)
		must(err)
		return s
	}
	s := replica()
	c.PreviousHistory, c.History = c.History, "two"
	c.RestoreCheckpoint = "incorrect"
	if err := initialize(ctx, c, store); err == nil {
		t.Fatal("ignored checkpoint mismatch")
	}
	must(s.Ready(ctx))
	c.RestoreCheckpoint, err = identity.Checkpoint(ctx, store, c.DataKey)
	must(err)
	must(initialize(ctx, c, store))
	if s.Ready(ctx) == nil {
		t.Fatal("old deployment remained ready")
	}
	replica()
}
