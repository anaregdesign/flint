// Command flint-checkpoint fingerprints an isolated issuer namespace for
// operator-managed backup verification. It never binds or modifies state.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/anaregdesign/flint/core/flashlightstore"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/server/internal/config"
)

func main() {
	c, err := config.LoadCheckpoint()
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	db, err := flashlightstore.Open(ctx, c.CarabinerURL, c.Namespace, c.CAFile, c.CertFile, c.KeyFile)
	if err != nil {
		log.Fatal("cannot open checkpoint namespace")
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
