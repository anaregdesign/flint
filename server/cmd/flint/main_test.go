package main

import (
	"os"
	"strings"
	"testing"
)

func TestStartupRejectsArgsAndMissingLimitsBeforeDependencies(t *testing.T) {
	original := os.Args
	t.Cleanup(func() { os.Args = original })
	t.Setenv("FLINT_SESSION_IDLE_TIMEOUT", "")
	for _, arg := range []string{"--help", "", "private-value"} {
		os.Args = []string{"flint", arg}
		if err := run(); err == nil || !strings.Contains(err.Error(), "arguments") || strings.Contains(err.Error(), "private-value") {
			t.Fatal("argument accepted or disclosed")
		}
	}
	os.Args = []string{"flint"}
	if err := run(); err == nil || !strings.Contains(err.Error(), "FLINT_SESSION_IDLE_TIMEOUT") {
		t.Fatal("invalid settings reached startup")
	}
}
