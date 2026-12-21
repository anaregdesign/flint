// Command fixturedb validates the explicit database name to provision before
// the disposable Carabiner replicas open their Flashlight registries.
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
