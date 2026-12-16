# Flint Web UI

The [Go server](../server/) serves this React Router SPA, its local fonts and artwork, the browser JSON API and OIDC endpoints on the same HTTPS origin. Use the [architecture](../docs/architecture.md) and [external specification](../docs/external-specification.md) for the deployment and authentication contracts. The original browser work is tracked in [Issue #19](https://github.com/anaregdesign/flint/issues/19). [Issue #28](https://github.com/anaregdesign/flint/issues/28) adds the administrator console and language selection.

## Build and check

Run from `web/` with Bun 1.3.14 and Node.js 24 LTS. Bun installs the locked packages. Node runs the React Router and Playwright tools. Prerendering requires a temporary loopback listener.

```sh
bun install --frozen-lockfile
bun run typecheck
bun run build
```

The artifact is `build/client/`, including `index.html`, `favicon.svg` and the hashed files under `assets/`. Deploy them together. Restart the Go server after replacing this bundle so the HTML and its Content Security Policy hashes match. The SPA has no runtime configuration file or separate Node server.

## Browser checks

Build first. Install Chromium with `bunx playwright install chromium`. On a fresh Linux CI runner, use `bunx playwright install --with-deps chromium` to include its system dependencies.

```sh
bun run e2e
bun run e2e:integrated
```

- `e2e` serves the production files through Playwright interception. It stubs browser API responses for pending and rejected requests, consent, withdrawal and direct navigation. It checks keyboard help, 320-pixel reflow, language switching with unsaved input, localized error handling, and pagination with private search filters. Screenshots are saved under `test-results/`.
- `e2e:integrated` also requires the Go toolchain specified in [go.mod](../server/go.mod) and a free loopback port 48572. Playwright starts [TestBrowserServer](../server/internal/httpserver/browser_test.go) and stops it after the run. The fixture uses a temporary TLS certificate, a test mailbox and an isolated in-memory store. Only this test configuration ignores the local certificate error. The test follows authorization through consent, PKCE exchange, RS256 verification via JWKS, UserInfo updates, withdrawal, revocation and silent SSO with a stable pairwise subject. Chromium's virtual authenticator exercises actual WebAuthn registration and assertions, adding and removing passkeys, profile edits, email replacement, recovery, session invalidation and logout. The administrator test uses a separate browser context for an ordinary user. It covers Japanese setup, role enforcement, suspension, reinstatement, promotion, demotion, reauthentication, client registration and editing, disablement and re-enablement, one-time secret rotation and 320-pixel navigation.

Neither suite needs live mail or personal credentials. These checks do not qualify a production deployment, Flashlight failover or other browser and authenticator combinations.

## Browser boundaries

React Router `clientLoader` and `clientAction` exports delegate to client use cases. Browser adapters use the native WebAuthn JSON codecs in a secure context. The issuer validates every operation and supplies the permitted callback after sign-in or consent. The UI loads no third-party scripts or profile images.

Confirmation and recovery links carry their secret in the fragment. The verification page removes it from the address bar and waits for an explicit action. Reopen the original link after refreshing the page. A tab can remember its pending application flow in session storage. The server checks its browser binding. When email opens elsewhere, complete enrollment there and return to the original tab to sign in.

## Language and administration

The language switch updates the current page in place. Its cookie is independent of the profile's optional `locale` claim. [Language selection](../docs/localization.md) defines the browser and mail policy. Human-readable messages use typed English keys and Japanese translations. Keep machine identifiers, client names and claim values unchanged.

The first administrator opens the operator-provided `/setup#grant=…` link and registers a passkey, then signs in. Active administrators can open `/admin` from their account. The [administration contract](../docs/administration.md) defines the server checks on every read and write. Every change requires fresh passkey verification. Email filters and continuation cursors travel in same-origin JSON POST bodies.

[Client administration](../docs/client-administration.md) keeps sector ownership fixed. A newly generated client secret appears once after a confirmed change. Save it securely before closing the dialog. Rotate the credential if the value is lost. Operator credentials and issuer signing private keys remain outside the UI.
