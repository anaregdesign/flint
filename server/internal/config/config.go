// Package config validates Flint's startup environment.
package config

import (
	"errors"
	"os"
	"time"

	shared "github.com/anaregdesign/flint/core/config"
)

// Config holds the validated settings for one Flint process.
type Config struct {
	SessionIdleTimeout time.Duration
	SessionMaxLifetime time.Duration
}

// Load rejects application arguments before reading the process environment.
func Load() (Config, error) {
	return parse(os.Args[1:], os.LookupEnv)
}

type lookupEnv = shared.Lookup

func parse(args []string, lookup lookupEnv) (Config, error) {
	if len(args) != 0 {
		return Config{}, errors.New("Flint accepts no command-line arguments")
	}
	idle, err := shared.Duration("FLINT_SESSION_IDLE_TIMEOUT", lookup)
	if err != nil {
		return Config{}, err
	}
	lifetime, err := shared.Duration("FLINT_SESSION_MAX_LIFETIME", lookup)
	if err != nil {
		return Config{}, err
	}
	return Config{SessionIdleTimeout: idle, SessionMaxLifetime: lifetime}, nil
}
