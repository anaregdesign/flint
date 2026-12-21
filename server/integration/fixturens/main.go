// Command fixturens validates the explicit namespace name to provision before
// the disposable Carabiner replicas open their Flashlight registries.
package main

import (
	"fmt"
	"log"

	"github.com/anaregdesign/flint/server/internal/config"
)

func main() {
	name, err := config.LoadNamespace()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(name)
}
