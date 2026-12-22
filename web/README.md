# Flint Web UI

The [Go server](../server/) serves this React Router SPA, its local fonts, the browser JSON API and OIDC endpoints on the same HTTPS origin. Use the [architecture](../docs/architecture.md) and [external specification](../docs/external-specification.md) for the deployment and authentication contracts. The original browser work is tracked in [Issue #19](https://github.com/anaregdesign/flint/issues/19). [Issue #28](https://github.com/anaregdesign/flint/issues/28) adds the administrator console and language selection.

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
- `e2e:integrated` also requires the Go toolchain specified in [go.mod](../server/go.mod) and a free loopback port 48572. Playwright starts [TestBrowserServer](../server/internal/httpserver/browser_test.go) and stops it after the run. The fixture uses a temporary TLS certificate, a test mailbox and an isolated in-memory store. Only this test configuration ignores the local certificate error. The test follows authorization through consent, PKCE exchange, RS256 verification via JWKS, UserInfo updates, withdrawal, revocation and silent SSO with a stable public subject across independently registered clients. It checks self-service registration, first-use consent, one-time secret display and grant invalidation on rotation. Chromium's virtual authenticator exercises actual WebAuthn registration and assertions, adding and removing passkeys, profile edits, email replacement, recovery, session invalidation and logout. The administrator test uses a separate browser context for an ordinary user. It covers Japanese setup, role enforcement, suspension, reinstatement, promotion, demotion, reauthentication, client registration and editing, disablement and re-enablement, one-time secret rotation and 320-pixel navigation.

The mail settings tests check switching between Gmail and Google Workspace SMTP Relay, saving with or without SMTP AUTH, credential safeguards, custom CA and client certificate uploads, password and certificate retention, removal and reset. The integrated test uses the OpenSSL CLI to generate temporary certificates in memory. Neither suite needs live mail or personal credentials. These checks do not qualify a production deployment, Flashlight failover or other browser and authenticator combinations.

CI also runs the [setup regression test](https://github.com/anaregdesign/flint/issues/39) in WebKit. It verifies that the Go server accepts the browser's POST to `/api/passkeys/begin` with the issuer's `Origin` and no `Referer`. It stops before saving a passkey on the device. Run it separately from the full Chromium suite so it starts with an unenrolled issuer.

```sh
bunx playwright install webkit
bun run e2e:integrated --browser=webkit --grep @issuer-origin
```

## Browser boundaries

React Router `clientLoader` and `clientAction` exports delegate to client use cases. Browser adapters use the native WebAuthn JSON codecs in a secure context. The issuer validates every operation and supplies the permitted callback after sign-in or consent. The UI loads no third-party scripts. The SPA's Content Security Policy permits HTTPS images for the optional profile preview.

For [queued changes](../docs/commands.md), HTTP 202 confirms acceptance. The UI shows a localized pending status and withholds success redirects, new codes and retry prompts. It never polls for the result or saves operation receipts. Public signup and recovery keep their account-independent inbox instructions.

Confirmation and recovery links carry their secret in the fragment. The verification page removes it from the address bar and waits for an explicit action. Before exchanging a signup or recovery link the browser checks WebAuthn support. If an in-app browser cannot create a passkey, open the original link in a current browser outside the mail app. Reopen the original link after refreshing the page.

For app-initiated requests, the issuer supplies the registered app name, client ID and destination origin on sign-in, signup and recovery pages. Check the destination before continuing, particularly for unverified applications. Every connected application receives the same public ID for your account at this issuer. A tab can remember its pending application flow in session storage. The server checks its browser binding. When email opens elsewhere, complete enrollment there and return to the original tab to sign in. If the app request has expired, start again at the app with the passkey you just created.

## Shared account controls

[Issue #52](https://github.com/anaregdesign/flint/issues/52) defines the [browser journeys](../docs/browser-journeys.md) for a shared issuer.

- **Account** shows important notices and [shared ID terms](../docs/account-center.md). Expand **Terms accepted** to revisit the original version and language of each decision. Use a fresh passkey proof for the JSON download or a deletion request. Track progress until the administrator deletes the account.
- **Account → Apps** includes connections that share only an identifier. Withdraw selected fields or every personal permission. Follow the registered links to manage local data or reach support. Disconnect one app after passkey verification. Disconnected apps require explicit approval to reconnect. Manage membership, content and public names in each app. Before asking the operator to delete your shared ID, review older and disconnected apps too.
- **Account → Developers** opens [Applications for developers](../docs/client-administration.md#self-service-applications). Register a server-side Web application with one exact HTTPS callback and a fresh passkey proof. Save the generated Client ID and Client Secret in your server configuration. The secret is shown once. Use the displayed issuer and Discovery URL with Authorization Code, PKCE S256 and the `openid` scope. Rotation invalidates the previous secret, codes and UserInfo tokens. You can revoke grants or disable the client. Ask the administrator to re-enable it.
- **Account → Sessions** lists sign-in times and expiry, marks the current session and offers individual and global sign-out. A partial page can be empty. Follow **Next page** to continue. [Participating applications](../docs/shared-issuer.md#revocation-deadline) enforce their own access deadlines.
- **Account → Passkeys** lets you name a key privately, see its registration date when known, remove it or report it lost. Loss also ends all issuer sessions. Keep a second key with an independent provider. Review [operator-assisted recovery](../docs/self-service.md#recovery-protection) before turning off email recovery.

## Passkey sign-in

On `/login`, choose **Sign in with a passkey** and select the passkey for the account you want. The same prompt handles OIDC account selection. Canceling the prompt or failing verification leaves an existing session in place. Successful sign-in resumes the requesting application’s original flow or opens your account.

[Issue #45](https://github.com/anaregdesign/flint/issues/45) retires the optional email field and saved suggestions. Opening the sign-in page removes the old `flint.loginEmails` key from this origin’s local storage when accessible. Sign-in works even if the browser blocks storage. Signup and recovery still use email.

## Profile

During initial passkey registration, including first administrator setup, the completing browser supplies its first valid preferred language tag and its IANA time zone when available. Each is optional. At **Account → Profile**, change or clear either field. Sign-in, recovery, adding a passkey and changing the interface language do not refill them.

The language list shows one entry per language. Select **Include regions and scripts** or search for a specific tag such as `pt-BR` or `zh-Hant` for more options. Saved tags retain their spelling until you change them.

The default icon is drawn locally from an account-specific seed. **Preview picture** contacts the HTTPS image host from your browser without a referrer. The host can see your IP address. Even a saved URL requires an explicit preview. Clear the URL to return to your default icon. Uploading a PNG or JPEG separately stores a normalized thumbnail. See the [profile contract](../docs/external-specification.md#optional-profile). Neither the default icon nor its seed is an OIDC claim.

## Language and administration

The language switch updates the current page in place. Its cookie is independent of the profile's optional `locale` claim. [Language selection](../docs/localization.md) defines the browser and mail policy. Human-readable messages use typed English keys and Japanese translations. Keep machine identifiers, client names and claim values unchanged.

The first administrator opens the operator-provided `/setup#grant=…` link and registers a passkey, then signs in. Active administrators can open `/admin` from their account. The [administration contract](../docs/administration.md) defines the server checks on every read and write. Every change requires fresh passkey verification. Email filters and continuation cursors travel in same-origin JSON POST bodies.

The local issuer uses **flint** as its initial display name. All four languages use the same service name in the interface, accessible labels and page titles. The [appearance editor](../docs/operations.md#change-the-service-name-and-theme) shows how the draft name will appear in the sign-in instructions. Discarding changes restores the saved name and theme.

[Issue #85](https://github.com/anaregdesign/flint/issues/85) centers sign-in on a white background by default. The authentication pages and preview share an inline SVG pattern. Monochrome uses layered squares, Night uses orbits, Dawn uses arches, Harbor uses waves and Sakura uses petals. Only the selected pattern is drawn, with no background image request. If appearance settings are unavailable, the Web UI can temporarily show the host and Monochrome theme. Reload the editor to retrieve the current settings before saving.

[Pending mail](../docs/admin-storage.md#mail-inspection) is a read-only view of legacy Flashlight rows. It stays empty in a clean command Namespace even while messages await delivery. Use [Whistle](../docs/operations.md#delivery-and-cleanup) for backlog, delivery history, dead letters and Redrive. **System** shows the most recent SMTP observation separately.

In [Mail settings](../docs/operations.md#change-mail-settings), **Use Gmail settings** copies the From address into the username. **Use Google Workspace SMTP Relay** keeps the sender and leaves the username blank. Enter the relay credentials separately or choose **No SMTP AUTH** if your organization authorizes the source IP and permits unauthenticated connections. Selecting a preset clears pending credentials and uploads. Verify and save the settings with a passkey, then check delivery separately.

[Client administration](../docs/client-administration.md) keeps registration ownership fixed. Administrators can disable, re-enable or revoke access for self-service applications. Only the owner can rotate their credentials. A newly generated client secret appears once after a confirmed change. Save it securely before closing the dialog. Rotate the credential if the value is lost. Operator credentials and issuer signing private keys remain outside the UI.
