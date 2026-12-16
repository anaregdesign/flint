# Runtime configuration

Flint takes **no application arguments**. Set tuning parameters in the process environment. The [Go loader](../server/internal/config/config.go) implements the [startup contract](external-specification.md#runtime-configuration) for session limits. The server entry point and deployment manifests are planned.

The [local and production URL examples](architecture.md#local-development-and-production) describe the planned deployment. The loader currently supports only the two session settings below. It supplies no default issuer, RP ID or listening port.

## Session limits

| Environment variable | Required | Example | Expiry |
| --- | --- | --- | --- |
| `FLINT_SESSION_IDLE_TIMEOUT` | Yes | `15m` | Last activity plus this interval |
| `FLINT_SESSION_MAX_LIFETIME` | Yes | `8h` | Original authentication time plus this interval |

Neither setting has a default. Use a positive duration with integer components in hours (`h`), minutes (`m`) or seconds (`s`). A single leading `+` is allowed. The maximum is `9223372036s`, the largest whole second that fits in Go's `time.Duration`. Use `1h30m` for 90 minutes. Values such as `90`, `1.5h`, `1000ms`, `0s` and strings containing whitespace are invalid.

The earlier deadline wins, including at equality. With the example values, a user who authenticates at 09:00 and is last active at 16:55 must authenticate again at 17:00. Either limit can be shorter. An OIDC request can require earlier reauthentication under the [browser flow](external-specification.md#browser-flow).

Each session keeps the limits in effect at authentication. A restart with longer limits cannot revive an expired session. Shorter limits apply to new sessions. If the change must take effect immediately, invalidate existing Flint sessions before the rollout.

## Startup and deployment

1. Launch the binary without flags, subcommands or positional arguments. Even `--help`, `--` and an empty argument fail before environment lookup.
2. Load the environment once in `server/internal/config`. Reject missing, empty, invalid or overflowing settings before connecting to Flashlight or binding a listener. Report the offending variable name and requirement. Never echo input values.
3. Pass typed values to constructors. Keep the same settings on every replica of an issuer. Coordinate restarts for changes so replicas with different policies do not serve the same issuer concurrently.

The following fragments illustrate the same settings. Keep the image entry point fixed to the Flint executable. Omit Compose `command` and Kubernetes `args`.

### Docker Compose

```yaml
services:
  flint:
    environment:
      FLINT_SESSION_IDLE_TIMEOUT: "15m"
      FLINT_SESSION_MAX_LIFETIME: "8h"
```

### Kubernetes container

```yaml
env:
  - name: FLINT_SESSION_IDLE_TIMEOUT
    value: "15m"
  - name: FLINT_SESSION_MAX_LIFETIME
    value: "8h"
```

## Adding settings

Document each new `FLINT_*` variable, its units, valid range and missing-value behavior alongside its Go tests. Keep runtime values out of the browser bundle and image build arguments. For key material, use environment variables to identify protected, mounted files. Do not add switches for authentication requirements or a second source of tuning such as a configuration file or CLI parser.
