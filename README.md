# Flint

Flint is a self-hosted OpenID Connect Provider for server-side Web applications and native clients. All clients of an issuer receive the same opaque public subject for an account. Each app needs its own user approval, even for identifier-only sign-in. Each issuer controls its own accounts, passkeys and keys.

The Go server and React Router UI run together on one HTTPS origin. Flint commits issuer state and pending jobs together in Flashlight. A separate [Worker](docs/worker.md) processes HTTP Push for mail, RP notifications and cleanup. Flint reaches Flashlight and Whistle through [one Carabiner origin](docs/carabiner.md) using two distinct mTLS identities. Whistle schedules delivery attempts, handles retries and keeps delivery history and dead letters. The initial implementation is for local development. [Production enrollment](docs/operations.md#before-launch) has separate acceptance checks. `id.anareg.design` is a provisional choice for Anareg.

For [shared sign-in](docs/shared-issuer.md), start each application with its own client and `scope=openid`. Sign-in leaves membership, publication rights and public names to the application. Users can [review connected apps](docs/connections.md), withdraw claim sharing, disconnect one service and [manage sessions and lost passkeys](docs/self-service.md). The [Go application example](core/examples/relyingparty/) illustrates the revalidation needed for revocation to reach local sessions.

The [Go and TypeScript SDKs](docs/clients.md) cover sign-in, linking existing members and logout. The [account center](docs/account-center.md) includes service links, acceptance history, a personal download and deletion requests. Use [access options](docs/access-options.md) for invitations, recovery codes and external OIDC. See [OAuth](docs/oauth.md) for API access and [operations](docs/platform.md) for lifecycle delivery, staff permissions and restore checks.

**Next design** · [One Namespace per issuer](docs/namespace.md) replaces database selection and application routing. It assumes fresh storage. The setup instructions below apply to the released version.

## Add sign-in to your service

Sign in and open **Account → Developers** (`/account/clients`). [Register your Web app](docs/integration.md#register-a-client) with a name and an exact HTTPS callback on a host you control. Verify with your passkey. Copy the client ID and one-time secret into your server's secret manager. Use the issuer's Discovery document, `client_secret_basic`, Authorization Code with PKCE S256 and `scope=openid`. The page also lets you rotate the secret, revoke grants and disable sign-in.

**Upgrade from v0.8.0.** Public subjects, self-service registration and the [v2 outbox](docs/worker.md#job-and-outbox) require a [fresh deployment](docs/operations.md#deploy-the-public-identity-contract). Use a new database, issuer identity, registrations, credentials and clean Whistle topics. Resolve outstanding deletion work and fence old writers before switching.

## Try it locally

Follow the [Compose prerequisites and certificate instructions](deploy/compose/README.md). From the repository root, run the following commands with a local Docker daemon.

```sh
docker build -t ghcr.io/anaregdesign/flint:local .
docker build -f worker/Dockerfile -t ghcr.io/anaregdesign/flint-worker:local .
scripts/flashlight-test.sh scripts/local.sh docker compose -f deploy/compose/compose.yaml up
```

Flint uses one [Flashlight database](docs/flashlight.md) per issuer. Set `FLINT_FLASHLIGHT_DATABASE` explicitly on every role. The disposable fixture supplies `local.flint.flashlight.main` by default. [Upgrade an existing issuer](docs/operations.md#move-an-existing-issuer-to-carabiner) using its current name. The collection remains `flint`.

Open [the sign-in page](https://localhost:8443/login) and choose **Create an account**. Read the terms, enter a test email address and open the confirmation link in [Mailpit](http://localhost:8025). Register a passkey, then [choose it to sign in](web/README.md#passkey-sign-in). The passkey determines which account you use. Stop the foreground command to discard the test database and credentials. The [local client example](docs/integration.md) requires a separate relying party.

The browser that completes registration supplies your initial profile language and time zone when available. In [Account → Profile](https://localhost:8443/account/profile), change or clear either value. Choose **Include regions and scripts** for more specific language tags. Flint draws a default icon for each account. **Preview picture** loads a supplied HTTPS URL directly in your browser.

The language switch independently changes the interface and future email requests between Japanese, English, Spanish and French.

For the first administrator, keep the fixture running and follow [local administrator enrollment](deploy/compose/README.md#enroll-the-local-administrator). Use the private setup link, register a passkey and sign in to [Administration](https://localhost:8443/admin). A public signup always creates an ordinary account.

Flint is the project name. The local issuer starts as **Anareg ID** with the Night theme. In [Administration → Appearance](https://localhost:8443/admin/appearance), preview a new display name and choose Night, Dawn, Harbor or Sakura. The default typeface is sans-serif, with Gothic fonts for Japanese.

Review the [registration terms](docs/operations.md#publish-registration-terms) in all four languages under **Administration → Terms of service**. In **Administration → Mail settings**, choose Gmail, Google Workspace SMTP Relay or a manual configuration. Check the [delivery instructions](docs/operations.md#change-mail-settings) before using a live relay.

## Container releases

The [Flint package](https://github.com/orgs/anaregdesign/packages/container/package/flint) on GHCR includes the Go server and Web UI for Linux amd64 and arm64. The [Worker package](https://github.com/orgs/anaregdesign/packages/container/package/flint-worker) runs independently on the same platforms. Run the Server and Worker from the same release. For `v0.10.0`, [configure the shared Carabiner origin](docs/operations.md#move-an-existing-issuer-to-carabiner) before replacing either process. Version `v0.9.0` requires a fresh issuer for public subjects, self-service registration and the v2 delivery format. Follow the [cutover procedure](docs/operations.md#deploy-the-public-identity-contract) before replacing a v0.8.0 deployment.

For a compatible release, set the shell variable `version` to the reviewed Git tag and pull both images at that version.

```sh
for image in flint flint-worker; do
  ref="ghcr.io/anaregdesign/$image:${version:?Set version to a compatible release tag}"
  docker pull "$ref" && docker buildx imagetools inspect "$ref"
done
```

For [Kubernetes](deploy/kubernetes/README.md), pin each index digest from the inspection output. See the [release procedure](docs/operations.md#publish-a-container-image) for tag rules and verification.

## Guides

- [Connect a client](docs/integration.md) explains shared identity, client authentication, PKCE, UserInfo and key rotation.
- [Administration](docs/administration.md) covers roles, [client management](docs/client-administration.md), [audit and pending mail](docs/admin-storage.md) and [language selection](docs/localization.md).
- [Configure Whistle](docs/operations.md#configure-whistle) and [troubleshoot delivery](docs/operations.md#delivery-and-cleanup) cover the five subscriptions, SMTP health and Redrive.
- [Configure Flint](docs/configuration.md) lists the environment variables. Flint takes no arguments.
- [Provision Flashlight](docs/flashlight.md) and [operate Flint](docs/operations.md) cover storage, account administration and recovery.
- [Architecture](docs/architecture.md) and [Web development](web/README.md) describe the code and build.
- [External specification](docs/external-specification.md) and [verification](docs/verification.md) distinguish the Lean model from implementation checks.

## Local checks

Use the Go version in [go.mod](server/go.mod), Elan for [Lean](formal/lean-toolchain), Python 3 for delivery terminology, Node.js 24 and Bun 1.3.14. See [browser prerequisites](web/README.md#browser-checks) for Chromium and WebKit. Build both local images above before the final command.

```sh
for module in core server worker; do
  (cd "$module" && go mod tidy -diff && go mod verify && go vet ./... && go test -race ./... && go build ./...) || exit 1
done
worker/check-sdk.sh
(cd formal && lake build && lake env lean -DwarningAsError=true Verify.lean && lake env leanchecker -v Flint)
scripts/check-delivery.sh
scripts/check-carabiner.sh
(cd web && bun install --frozen-lockfile && bun run typecheck && bun run build && bunx playwright install chromium webkit && bun run e2e && bun run e2e:integrated && bun run e2e:integrated --browser=webkit --grep @issuer-origin)
(cd sdk/typescript && bun install --frozen-lockfile && bun run test)
bun test deploy/kubernetes/manifest.test.ts
FLINT_TEST_FLASHLIGHT_OTHER_DATABASE=local.flint.flashlight.isolation scripts/flashlight-test.sh
FLINT_FLASHLIGHT_DATABASE=local.flint.flashlight.ci scripts/flashlight-test.sh scripts/local.sh scripts/compose-smoke.sh
```
