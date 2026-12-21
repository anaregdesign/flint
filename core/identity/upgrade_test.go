package identity_test

import (
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
)

func TestIncompatibleDeploymentRemainsUntouched(t *testing.T) {
	ctx := t.Context()
	for _, name := range []string{"History", "HistoryV2", "HistoryV3", "HistoryV4", "PublicHistory", "mixed", "no-phase"} {
		t.Run(name, func(t *testing.T) {
			db := &observedStore{Store: teststore.New()}
			s := &identity.Service{Store: db, Issuer: "https://id.example", History: "h", Now: time.Now, ReceiptTTL: time.Hour}
			marker := map[string]any{"Issuer": s.Issuer, "Ready": true, name: "h"}
			if name == "mixed" || name == "no-phase" {
				delete(marker, name)
				marker["DeliveryHistory"] = "h"
				if name == "mixed" {
					marker["HistoryV4"] = "h"
				} else {
					marker["Ready"] = false
				}
			}
			tx := s.Begin(ctx)
			if err := tx.Create("deployment", marker, time.Time{}); err != nil {
				t.Fatal(err)
			}
			if err := tx.Create(identity.Key("history", "h"), true, time.Time{}); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			before := db.writes
			if s.OpenReplica(ctx) == nil || s.BeginBootstrap(ctx, "") == nil {
				t.Fatal("accepted incompatible deployment")
			}
			s.History = "new"
			if s.BeginBootstrap(ctx, "h") == nil || db.writes != before {
				t.Fatal("restore bypassed format boundary")
			}
		})
	}
}
