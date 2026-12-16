# Flint Web UI

The [Go server](../server/) serves this React Router SPA, its local fonts and artwork, the browser JSON API and OIDC endpoints on the same HTTPS origin. Use the [architecture](../docs/architecture.md) and [external specification](../docs/external-specification.md) for the deployment and authentication contracts. See [Issue #19](https://github.com/anaregdesign/flint/issues/19) for the browser work.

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

- `e2e` serves the production files through Playwright interception. It stubs browser API responses for pending and rejected requests, consent, withdrawal and direct navigation. It checks keyboard help and 320-pixel reflow and captures screenshots under `test-results/`.
- `e2e:integrated` also requires the Go toolchain specified in [go.mod](../server/go.mod) and a free loopback port 48572. Playwright starts [TestBrowserServer](../server/internal/httpserver/browser_test.go) and stops it after the run. The fixture uses a temporary TLS certificate, a test mailbox and an isolated in-memory store. Only this test configuration ignores the local certificate error. The test follows authorization through consent, PKCE exchange, RS256 verification via JWKS, UserInfo updates, withdrawal, revocation and silent SSO with a stable pairwise subject. Chromium's virtual authenticator exercises actual WebAuthn registration and assertions, adding and removing passkeys, profile edits, email replacement, recovery, session invalidation and logout.

Neither suite needs live mail or personal credentials. These checks do not qualify a production deployment, Flashlight failover or other browser and authenticator combinations.

## Browser boundaries

React Router `clientLoader` and `clientAction` exports delegate to client use cases. Browser adapters use the native WebAuthn JSON codecs in a secure context. The issuer validates every operation and supplies the permitted callback after sign-in or consent. The UI loads no third-party scripts or profile images.

Confirmation and recovery links carry their secret in the fragment. The verification page removes it from the address bar and waits for an explicit action. Reopen the original link after refreshing the page. A tab can remember its pending application flow in session storage. The server checks its browser binding. When email opens elsewhere, complete enrollment there and return to the original tab to sign in.
