// Command flint-checkpoint fingerprints an isolated issuer database for
// operator-managed backup verification. It never binds or modifies state.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/anaregdesign/flint/server/internal/config"
	"github.com/anaregdesign/flint/server/internal/flashlightstore"
	"github.com/anaregdesign/flint/server/internal/identity"
)

func main() {
	c, err := config.LoadRuntime()
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	db, err := flashlightstore.Open(ctx, c.FlashlightURL, c.FlashlightDatabase, c.CAFile, c.CertFile, c.KeyFile)
	if err != nil {
		log.Fatal("cannot open checkpoint database")
	}
	defer db.Close()
	sealed, err := identity.SealStore(db, c.DataKey)
	if err != nil {
		log.Fatal("invalid data key")
	}
	value, err := identity.Checkpoint(ctx, sealed, c.DataKey)
	if err != nil {
		log.Fatal("cannot establish checkpoint")
	}
	fmt.Println(value)
}
