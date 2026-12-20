package identity_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/teststore"
)

func TestSharedIssuerMarkerUpgrade(t *testing.T) {
	ctx := t.Context()
	for _, test := range []struct {
		name, legacy, current string
		reserve, want         bool
	}{
		{"original", "h", "", true, true},
		{"v0.6", "", "h", true, true},
		{"v0.6 without reservation", "", "h", false, false},
		{"missing reservation", "h", "", false, false},
		{"conflicting markers", "h", "h", true, false},
		{"unknown history", "unrelated", "", true, false},
		{"malformed", "", "", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := teststore.New()
			s := &identity.Service{Store: db, Issuer: "https://id.example", History: "h", Now: time.Now, ReceiptTTL: time.Hour}
			tx := s.Begin(ctx)
			if err := tx.Create("deployment", map[string]string{"Issuer": s.Issuer, "History": test.legacy, "HistoryV2": test.current}, time.Time{}); err != nil {
				t.Fatal(err)
			}
			if test.reserve {
				mark := test.legacy
				if mark == "" {
					mark = test.current
				}
				if err := tx.Create(identity.Key("history", mark), true, time.Time{}); err != nil {
					t.Fatal(err)
				}
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			before, err := db.Get(ctx, "deployment")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Bind(ctx); (err == nil) != test.want {
				t.Fatalf("unexpected bind result %v", err)
			}
			if !test.want {
				return
			}
			after, err := db.Get(ctx, "deployment")
			if err != nil {
				t.Fatal(err)
			}
			var old struct{ Issuer, History, HistoryV2, HistoryV3 string }
			if err := json.Unmarshal(after.Data, &old); err != nil || old.History != "" || old.HistoryV2 != "" || old.HistoryV3 != s.History || old.Issuer != s.Issuer {
				t.Fatal("legacy reader accepted new history")
			}
			if err := db.Apply(ctx, []identity.Change{{Key: "deployment", Kind: "check", Version: before.Version}}); !errors.Is(err, identity.ErrConflict) {
				t.Fatal("old writer was not fenced")
			}
			peer := &identity.Service{Store: db, Issuer: s.Issuer, History: s.History, Now: time.Now, ReceiptTTL: time.Hour}
			if err := peer.Bind(ctx); err != nil {
				t.Fatal(err)
			}
			if err := s.Ready(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
