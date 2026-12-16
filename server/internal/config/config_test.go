package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	original := os.Args
	t.Cleanup(func() { os.Args = original })
	t.Setenv("FLINT_SESSION_IDLE_TIMEOUT", "15m")
	t.Setenv("FLINT_SESSION_MAX_LIFETIME", "8h")

	os.Args = []string{"flint"}
	got, err := Load()
	want := Config{SessionIdleTimeout: 15 * time.Minute, SessionMaxLifetime: 8 * time.Hour}
	if err != nil || got != want {
		t.Fatalf("Load() = %+v, %v, want %+v", got, err, want)
	}

	os.Args = []string{"flint", "--session-idle-timeout=1h"}
	if got, err := Load(); err == nil || got != (Config{}) {
		t.Errorf("Load() with an argument = %+v, %v, want no configuration and an error", got, err)
	}
}

func TestSessionDurations(t *testing.T) {
	for _, tt := range []struct {
		idle, lifetime string
		want           Config
	}{
		{"15m", "1h30m", Config{15 * time.Minute, 90 * time.Minute}},
		{"+45s", "0m10s", Config{45 * time.Second, 10 * time.Second}},
		{"1s", "9223372036s", Config{time.Second, 9223372036 * time.Second}},
	} {
		t.Run(tt.idle, func(t *testing.T) {
			values := map[string]string{
				"FLINT_SESSION_IDLE_TIMEOUT": tt.idle,
				"FLINT_SESSION_MAX_LIFETIME": tt.lifetime,
			}
			got, err := parse(nil, func(k string) (string, bool) {
				v, ok := values[k]
				return v, ok
			})
			if err != nil || got != tt.want {
				t.Fatalf("parse() = %+v, %v, want %+v", got, err, tt.want)
			}
		})
	}
}

func TestInvalidSessionDuration(t *testing.T) {
	for _, name := range []string{"FLINT_SESSION_IDLE_TIMEOUT", "FLINT_SESSION_MAX_LIFETIME"} {
		t.Run(name, func(t *testing.T) {
			for _, raw := range []string{
				"", " ", " 15s", "10m ", "30", "0s", "-1s", "1d", "1.5h", "1000ms",
				"1.0000000001s", "9223372037s", "9223372036854775808ns9223372036854775808ns1s",
				"private-value",
			} {
				got, err := parse(nil, func(k string) (string, bool) {
					if k == name {
						return raw, true
					}
					return "1h", true
				})
				if got != (Config{}) || err == nil || !strings.Contains(err.Error(), name) {
					t.Errorf("invalid %s = %q returned %+v, %v", name, raw, got, err)
				} else if strings.TrimSpace(raw) != "" && strings.Contains(err.Error(), raw) {
					t.Errorf("diagnostic leaked the value of %s", name)
				}
			}
			_, err := parse(nil, func(k string) (string, bool) { return "1h", k != name })
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("absent %s returned %v", name, err)
			}
		})
	}
}

func TestRejectArgumentsBeforeEnvironment(t *testing.T) {
	for _, arg := range []string{"", "--", "--help", "private-argument"} {
		_, err := parse([]string{arg}, func(string) (string, bool) {
			t.Fatal("read the environment before rejecting arguments")
			return "", false
		})
		if err == nil || (arg != "" && strings.Contains(err.Error(), arg)) {
			t.Errorf("unexpected argument diagnostic: %v", err)
		}
	}
}
