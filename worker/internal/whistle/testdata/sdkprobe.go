// Compiled separately under Whistle's go.mod by check-sdk.sh.
package main

import (
	"os"

	"github.com/anaregdesign/whistle/sdk"
	"google.golang.org/protobuf/proto"
)

func main() {
	d, err := sdk.DecodePush(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(d)
	if err != nil {
		panic(err)
	}
	if _, err := os.Stdout.Write(b); err != nil {
		panic(err)
	}
}
