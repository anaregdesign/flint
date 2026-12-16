// Command fixturedb resolves the database to provision before starting the
// disposable Flashlight servers. Use Flint's own default and validation.
package main

import (
	"fmt"
	"log"

	"github.com/anaregdesign/flint/server/internal/config"
)

func main() {
	name, err := config.LoadFlashlightDatabase()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(name)
}
