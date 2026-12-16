// Package config validates Flint's startup environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"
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

type lookupEnv func(string) (string, bool)

func parse(args []string, lookup lookupEnv) (Config, error) {
	if len(args) != 0 {
		return Config{}, errors.New("Flint accepts no command-line arguments")
	}
	idle, err := sessionDuration("FLINT_SESSION_IDLE_TIMEOUT", lookup)
	if err != nil {
		return Config{}, err
	}
	lifetime, err := sessionDuration("FLINT_SESSION_MAX_LIFETIME", lookup)
	if err != nil {
		return Config{}, err
	}
	return Config{SessionIdleTimeout: idle, SessionMaxLifetime: lifetime}, nil
}

// Restrict the syntax before parsing so fractional input cannot round to a whole second.
var wholeSeconds = regexp.MustCompile(`^[+]?([0-9]+[hms])+$`)

func sessionDuration(name string, lookup lookupEnv) (time.Duration, error) {
	raw, ok := lookup(name)
	if !ok {
		return 0, fmt.Errorf("%s is required", name)
	}
	if wholeSeconds.MatchString(raw) {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d, nil
		}
	}
	return 0, fmt.Errorf("%s must be a positive duration in integer h, m or s units", name)
}
