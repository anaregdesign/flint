# Runtime configuration

Flint takes **no application arguments**. Set tuning parameters in the process environment. The [runtime loader](../server/internal/config/runtime.go) reads these settings once during startup. There is no default issuer, RP ID or listening port. See [environment isolation](architecture.md#environment-isolation).

## Process settings

- **Server** runs `/flint` from the Server image. Only this service needs the Web bundle, Whistle publisher key, management and monitoring credentials, interactive authentication settings and admission limits. Select the issuer TLS mode below.
- **Checkpoint** runs `/flint-checkpoint` from the same image. Give it the Carabiner origin and CA, explicit Flashlight Namespace name, Document certificate and key, and data key.
- **Initializer** runs `/flint-init` offline. Add the issuer, history, client and signing files, ID token TTL, receipt TTL and audit TTL to the checkpoint settings. Set the two restore variables only as described under [recovery](operations.md#backup-and-restore). Both serving roles reject these variables, even if empty.
- **Worker** runs `/flint-worker` from its own image. Use the same issuer, history, client and signing files, storage settings, data key, ID token and receipt TTLs as the initializer. Provide `FLINT_RP_NAME`, SMTP defaults, `FLINT_NOTIFICATION_TTL` and the same optional `FLINT_INVITATION_ONLY` as the Server. The Worker requires a separate listener and the following transport settings. Keep Whistle publisher, administrator and restore credentials off the Worker. Keep Whistle operator credentials outside both services.

| Worker environment variable | Requirement |
| --- | --- |
| `FLINT_HEALTH_ADDR` | Optional private HTTP address for [probes](health.md), for example `:8081`. Omit to disable. Keep this port separate from ingress. |
| `FLINT_LISTEN` | TCP address and port, e.g. `:8443`. Set it explicitly, including behind an authenticated ingress. |
| `FLINT_TLS_CERT_FILE`, `FLINT_TLS_KEY_FILE` | TLS certificate chain for the Worker host and matching key. Required together except on literal loopback or with private authenticated ingress. |
| `FLINT_PUSH_AUTH` | Defaults to `bearer`. Select `ingress` only if an exclusive upstream verifies the sender and there is no direct path to the listener. |
| `FLINT_WHISTLE_CREDENTIAL_DIR` | In bearer mode mount four distinct Push tokens of 32–4096 bytes each as `NAME.push` for `mail.auth`, `mail.notification`, `events` and `purge`. Omit this directory for authenticated ingress. |

See the [Worker loader](../worker/internal/config/config.go), [shared settings](../core/config/runtime.go) and [Kubernetes Secrets](../deploy/kubernetes/README.md#prepare-the-issuer). Authenticate Whistle on every Push. Disable request replay and automatic proxy retries. Whistle owns each delivery attempt.

### Managed ingress

- For a managed TLS endpoint, set `FLINT_TLS_TERMINATION=ingress` on **Server only**. The Server listens for HTTP on the internal hop. Omit both TLS file variables entirely and set `FLINT_LISTEN` to `:PORT` or `0.0.0.0:PORT`, replacing `PORT` with the actual numeric value supplied in `PORT`, for example `:8080`. Preserve the original issuer Host and HTTPS browser Origin. Prevent direct access to the internal listener.
- For an HTTP listener on the **Worker**, set `FLINT_PUSH_AUTH=ingress`, omit the Worker TLS files and set `FLINT_LISTEN` explicitly to the container port. Only use this mode when the private ingress authenticates the Whistle caller before forwarding and cannot be bypassed. The Worker performs no bearer check in this mode. An externally reachable URL or a forwarded identity header alone is insufficient.
- With direct Worker TLS use bearer mode and four route tokens. Configure Whistle with the matching tokens and Worker HTTPS endpoints. The Server needs no Worker URL or shared wake credential.

Configure [Whistle subscriptions](operations.md#configure-whistle) with Continue enabled and [Flashlight TTL](operations.md#configure-carabiner) at Namespace initialization. Follow the [cutover procedure](operations.md#deploy-the-public-identity-contract) before enabling writers. See [scale to zero](operations.md#scale-to-zero) for idle and cold-start checks.

## Session limits

| Environment variable | Required | Example | Expiry |
| --- | --- | --- | --- |
| `FLINT_SESSION_IDLE_TIMEOUT` | Yes | `15m` | Last activity plus this interval |
| `FLINT_SESSION_MAX_LIFETIME` | Yes | `8h` | Original authentication time plus this interval |

Neither setting has a default. Use a positive duration with integer components in hours (`h`), minutes (`m`) or seconds (`s`). A single leading `+` is allowed. The maximum is `9223372036s`, the largest whole second that fits in Go's `time.Duration`. Use `1h30m` for 90 minutes. Values such as `90`, `1.5h`, `1000ms`, `0s` and strings containing whitespace are invalid.

The earlier deadline wins, including at equality. With the example values, a user who authenticates at 09:00 and is last active at 16:55 must authenticate again at 17:00. Either limit can be shorter. An OIDC request can require earlier reauthentication under the [browser flow](external-specification.md#browser-flow).

Each session keeps the limits in effect at authentication. A restart with longer limits cannot revive an expired session. Shorter limits apply to new sessions. If the change must take effect immediately, invalidate existing Flint sessions before the rollout.

## Runtime settings

All entries are required unless marked optional. Values in the [local fixture](../scripts/local.sh) and [Compose service](../deploy/compose/compose.yaml) are examples. Mount file references read-only. Keep replicas of each role consistent. The tables describe Server settings unless a row states a different role. See [process settings](#process-settings) for the other executables.

| Environment variable | Requirement |
| --- | --- |
| `FLINT_ISSUER` | Canonical HTTPS origin such as `https://localhost:8443`. Use a lowercase host, no trailing slash, no explicit default port, no path, query, credentials or fragment. Its host is the RP ID. |
| `FLINT_RP_NAME` | Initial public service name, for example `flint`. See [display name validation](#display-name-validation). |
| `FLINT_HISTORY` | Stable unique identifier for this Namespace history. Keep it across restarts. |
| `FLINT_PREVIOUS_HISTORY` | Initializer only. Optional distinct previous ID, only during [isolated restore](operations.md#backup-and-restore). No surrounding whitespace on either ID. |
| `FLINT_HEALTH_ADDR` | Optional private HTTP address for [probes](health.md), for example `:8081`. Omit to disable. Keep this port separate from ingress. |
| `FLINT_LISTEN` | TCP bind address with port 1–65535, for example `:8443` inside a container. |
| `FLINT_WEB_DIR` | Built SPA directory, `/web` in the image. Includes the four standard translations of the [registration terms](operations.md#publish-registration-terms). |
| `FLINT_TLS_TERMINATION` | Optional. Omit for direct TLS. The only nonempty value is `ingress`, which requires `PORT` and the [managed ingress settings](#managed-ingress). |
| `FLINT_TLS_CERT_FILE`, `FLINT_TLS_KEY_FILE` | For direct TLS, a currently valid PEM certificate chain covering the issuer host and matching private key. Omit both in ingress mode. |
| `FLINT_WHISTLE_CERT_FILE`, `FLINT_WHISTLE_KEY_FILE` | Server only. Publisher client PEM chain and matching key for Publish and LookupPublish. Its one URI SAN must differ from the Document identity. |
| `FLINT_CARABINER_URL`, `FLINT_CARABINER_CA_FILE` | One private HTTPS origin without path, trailing slash, query or fragment and its PEM trust bundle. All roles use this endpoint. For example, `https://carabiner:8080`. |
| `FLINT_NAMESPACE` | Required on every role. Use one [logical name](flashlight.md#provision-an-issuer) matching `^[a-z][a-z0-9-]{0,52}$`. For example, set `flint` for both products. Empty, physical and padded names fail startup. |
| `FLINT_FLASHLIGHT_CERT_FILE`, `FLINT_FLASHLIGHT_KEY_FILE` | PEM Document client chain with one authorized URI SAN and its matching private key for mTLS. |
| `FLINT_CLIENTS_FILE`, `FLINT_SIGNING_KEYS_FILE` | Revisioned [client and signing JSON](integration.md). Keep client credentials and signing keys separate. |
| `FLINT_DATA_KEY_FILE` | 32 random bytes encoded as unpadded base64url. Used for record encryption and to derive command encryption keys, private address indexes and account icon seeds. Back up separately. |
| `FLINT_METRICS_TOKEN_FILE` | Independent 32 random bytes encoded as unpadded base64url for private `GET /metrics`. Reuse of the data or operator secret fails startup. |
| `FLINT_OPERATOR_TOKEN_FILE` | Independent 32 random bytes encoded as unpadded base64url. Use the encoded string as the [management bearer token](operations.md#account-administration). |
| `FLINT_SMTP_ADDR`, `FLINT_SMTP_FROM` | SMTP host and port 1–65535 with STARTTLS, plus a single sender address without a display name. |
| `FLINT_SMTP_CA_FILE` | Worker only. Optional PEM trust bundle replacing system roots for SMTP. |
| `FLINT_SMTP_USER`, `FLINT_SMTP_PASSWORD_FILE` | For SMTP authentication, configure the username on both services and mount its password file only on the Worker. Omit both for a trusted relay. Trailing line endings are removed from the password file. |
| `FLINT_RATE_LIMIT` | Integer requests per fixed window, 1–1000000. Each protected route and direct peer IP has a bucket. Link attempts also have an address bucket per pool. Account for gateway and NAT sharing. |
| `FLINT_SIGNUP_PAUSED` | Exactly `true` or `false`. The example uses `false`. Pause new public signup link requests only. |
| `FLINT_SEND_LIMIT` | Total link admission budget split across two fixed-window pools, integer 2–1000000. |
| `FLINT_RECOVERY_RESERVE` | Recovery-only attempts, integer from 1 to one less than `FLINT_SEND_LIMIT`. |
| `FLINT_MAX_KEYS` | Integer passkeys per account, 2–12. |

### Optional features

Omit unused variables on all replicas. Boolean switches default to false and accept only `true` or `false`.

| Environment variable | Purpose |
| --- | --- |
| `FLINT_SUPPORT_URL` | Public HTTPS contact page, up to 2048 bytes, no user information. |
| `FLINT_INVITATION_ONLY` | Require [administrator invitations](access-options.md) for new accounts. |
| `FLINT_EXTERNAL_OIDC_FILE` | Private JSON for one [external OIDC provider](access-options.md), at most 64 KiB. |
| `FLINT_LOGIN_ALERTS` | Queue a localized email on successful sign-in. |
| `FLINT_MANAGEMENT_TOKEN_FILE` | Enable [client automation](platform.md#delegation-and-automation) with 32 independent random bytes encoded as unpadded base64url. |
| `FLINT_RESTORE_CHECKPOINT_FILE` | Initializer only. Optional protected [offline checkpoint](platform.md#offline-checkpoint) for the first isolated bind with `FLINT_PREVIOUS_HISTORY`. Remove both after restore. |

### SMTP defaults and overrides

Supply the same startup settings on each replica. They apply until an administrator saves [mail settings](administration.md#mail-settings) and again after reset. Startup secrets remain file references even when an administrator keeps an existing password. Rotating a mounted file requires restarting the replicas. Startup uses STARTTLS, TLS 1.2 or later, and AUTH PLAIN when a username and password are configured. Leave `FLINT_SMTP_CA_FILE` unset for system roots.

The console can select the startup trust pool, system roots independently of the startup file, or only the uploaded CA bundle for SMTP. It can also select implicit TLS, AUTH LOGIN and an optional SMTP client certificate. These overrides and any passwords or keys submitted in the console are encrypted in the issuer record. They have no effect on HTTPS, Flashlight or the operating system trust store. The [Gmail and Google Workspace SMTP Relay presets](operations.md#change-mail-settings) fill these same fields and leave the environment unchanged.

A private relay must use the exact startup host and port. For any other endpoint the dialer rejects loopback, link-local, private, carrier-grade NAT and other non-global unicast destinations at connect time. Restrict outbound network access to trusted relays. A mail administrator can change where future verification links are delivered.

## Display name validation

Every replica requires the same valid `FLINT_RP_NAME` at startup. Use 1–64 Unicode code points after trimming surrounding whitespace, including a visible letter, number, punctuation mark or symbol. Flint rejects invalid UTF-8, U+FFFD, control characters, bidirectional controls and line or paragraph separators before trimming. The [same validation](administration.md#issuer-appearance) applies to administrator edits.

Until the first save, the issuer uses this name and the white Monochrome theme (`mono`). [Saved appearance settings](operations.md#change-the-service-name-and-theme) in Flashlight take precedence across restarts. Changing the environment cannot override a saved name. The RP ID remains the host of `FLINT_ISSUER`.

Upgrade all replicas before saving `mono`. Earlier versions reject a stored `mono` value. Before rolling back, save one of the [other four themes](administration.md#issuer-appearance) if `mono` was saved.

The standard registration terms use the effective display name. Administrators publish custom translations in the console. Those texts are stored in Flashlight and keep their wording when the name changes. The browser supplies optional registration preferences. Neither feature requires additional environment variables.

### Other durations

Use the same syntax and bounds as the session settings. All are required. Set an interval long enough for the intended action.

| Environment variable | Local example | Controls |
| --- | --- | --- |
| `FLINT_CODE_TTL` | `60s` | Authorization code lifetime |
| `FLINT_FLOW_TTL` | `10m` | Pending authorization and browser binding |
| `FLINT_ID_TOKEN_TTL` | `5m` | Signed ID token lifetime |
| `FLINT_ACCESS_TOKEN_TTL` | `10m` | UserInfo and API access token lifetime |
| `FLINT_LINK_TTL` | `15m` | Mail confirmation and recovery links |
| `FLINT_GRANT_TTL` | `5m` | One-use enrollment after confirmation or operator verification |
| `FLINT_CHALLENGE_TTL` | `2m` | WebAuthn ceremony |
| `FLINT_PROOF_TTL` | `2m` | Reauthentication for a protected edit |
| `FLINT_AUDIT_TTL` | `168h` | Retention of audit events |
| `FLINT_RECEIPT_TTL` | `24h` | Commit reconciliation records, minimum `1m` |
| `FLINT_NOTIFICATION_TTL` | `24h` | Maximum notification delivery period, shortened by link expiry. Whistle retries and Redrive preserve this deadline. |
| `FLINT_SEND_COOLDOWN` | `30s` | Minimum interval per normalized address within each pool, including across window boundaries |
| `FLINT_RATE_WINDOW` | `1m` | Fixed window for request and send limits |

## Mail admission

For queued operations the Worker checks and charges limits when applying the command. A public HTTP 202 confirms admission to Whistle only. It cannot promise an available send slot, an eligible address or mail delivery. Apply independent request limits at the trusted ingress before Publish.

The example sets `FLINT_SEND_LIMIT=60`, `FLINT_RECOVERY_RESERVE=15` and `FLINT_RATE_WINDOW=1m`. Signup and email changes share 45 admissions. Recovery has 15. The two windows start independently on first admission and cannot borrow from each other. They span all replicas. A valid request for an ineligible address still consumes capacity. Security notifications and SMTP retries need separate relay capacity. See the [admission rules](shared-issuer.md#admission-and-observability).

Set `FLINT_SIGNUP_PAUSED=true` across replicas in a coordinated restart to refuse new signup requests with HTTP 503 `signup_paused`. Issued links and grants retain their deadlines. Passkey login and recovery remain available. Use per-client limits at the trusted gateway, including when many users share the same backend peer address.

## Startup and deployment

1. Launch the binary without flags, subcommands or positional arguments. Even `--help`, `--` and an empty argument fail before environment lookup.
2. Load the environment once in each executable’s config package, using the shared validators in `core/config`. Reject missing, empty, invalid or overflowing settings before connecting to Flashlight or binding a listener. Report the offending variable name and requirement. Never echo input values.
3. Pass typed values to constructors. Keep the same settings on every replica of an issuer. Coordinate restarts for changes so replicas with different policies do not serve the same issuer concurrently.

The following fragments show only the two session settings. Keep the image entry point fixed to the Flint executable. Omit Compose `command` and Kubernetes `args`.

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
