# Flint

Flint is a self-hosted OpenID Connect Provider for server-side Web applications and native clients. All clients of an issuer receive the same opaque public subject for an account. Each app needs its own user approval, even for identifier-only sign-in. Each issuer controls its own accounts, passkeys and keys.

The Go Server and React Router UI share one HTTPS origin. The Server writes synchronous changes to Flashlight. For each [asynchronous operation](docs/commands.md) it publishes one encrypted command directly to Whistle. The [Worker](docs/worker.md) runs only on authenticated HTTP Push, applies the changes in Flashlight, sends any required mail or RP notifications and completes cleanup. Whistle retains the command and schedules retries until settlement or dead-letter handling.

Both Flint services are stateless and can [scale to zero](docs/operations.md#scale-to-zero). Flashlight and Whistle own independent storage behind [one Carabiner origin](docs/carabiner.md). Each uses its own mTLS client identity. The initial implementation is for local development. [Production enrollment](docs/operations.md#before-launch) has separate acceptance checks. `id.anareg.design` is a provisional choice for Anareg.

For [shared sign-in](docs/shared-issuer.md), start each application with its own client and `scope=openid`. Sign-in leaves membership, publication rights and public names to the application. Users can [review connected apps](docs/connections.md), withdraw claim sharing, disconnect one service and [manage sessions and lost passkeys](docs/self-service.md). The [Go application example](core/examples/relyingparty/) illustrates the revalidation needed for revocation to reach local sessions.

The [Go and TypeScript SDKs](docs/clients.md) cover sign-in, linking existing members and logout. The [account center](docs/account-center.md) includes service links, acceptance history, a personal download and deletion requests. Use [access options](docs/access-options.md) for invitations, recovery codes and external OIDC. See [OAuth](docs/oauth.md) for API access and [operations](docs/platform.md) for lifecycle delivery, staff permissions and restore checks.

Use [one Namespace per issuer](docs/namespace.md) and fresh storage. Both product SDKs use the same logical name on every replica.

## Add sign-in to your service

Sign in and open **Account → Developers** (`/account/clients`). [Register your Web app](docs/integration.md#register-a-client) with a name and an exact HTTPS callback on a host you control. Verify with your passkey. Copy the client ID and one-time secret into your server's secret manager. Use the issuer's Discovery document, `client_secret_basic`, Authorization Code with PKCE S256 and `scope=openid`. The page also lets you rotate the secret, revoke grants and disable sign-in.

## Try it locally

Follow the [Compose prerequisites and certificate instructions](deploy/compose/README.md). From the repository root, run the following commands with a local Docker daemon.

```sh
docker build -t ghcr.io/anaregdesign/flint:local .
docker build -f worker/Dockerfile -t ghcr.io/anaregdesign/flint-worker:local .
scripts/flashlight-test.sh scripts/local.sh docker compose -f deploy/compose/compose.yaml up
```

Set `FLINT_NAMESPACE` explicitly on every role. The disposable fixture supplies `flint` and provisions `flashlight.flint` and `whistle.flint`. See [storage setup](docs/flashlight.md).

Open [the sign-in page](https://localhost:8443/login) and choose **Create an account**. Read the terms, enter a test email address and open the confirmation link in [Mailpit](http://localhost:8025). Register a passkey, then [choose it to sign in](web/README.md#passkey-sign-in). The passkey determines which account you use. Stop the foreground command to discard the test Namespace and credentials. The [local client example](docs/integration.md) requires a separate relying party.

The browser that completes registration supplies your initial profile language and time zone when available. In [Account → Profile](https://localhost:8443/account/profile), change or clear either value. Choose **Include regions and scripts** for more specific language tags. Flint draws a default icon for each account. **Preview picture** loads a supplied HTTPS URL directly in your browser.

The language switch independently changes the interface and future email requests between Japanese, English, Spanish and French.

For the first administrator, keep the fixture running and follow [local administrator enrollment](deploy/compose/README.md#enroll-the-local-administrator). Use the private setup link, register a passkey and sign in to [Administration](https://localhost:8443/admin). A public signup always creates an ordinary account.

The local issuer starts as **flint** with the white Monochrome theme. In [Administration → Appearance](https://localhost:8443/admin/appearance), preview a new display name and choose Monochrome, Night, Dawn, Harbor or Sakura. Each uses a different geometric SVG pattern around the centered sign-in controls. The default typeface is sans-serif, with Gothic fonts for Japanese.

Review the [registration terms](docs/operations.md#publish-registration-terms) in all four languages under **Administration → Terms of service**. In **Administration → Mail settings**, choose Gmail, Google Workspace SMTP Relay or a manual configuration. Check the [delivery instructions](docs/operations.md#change-mail-settings) before using a live relay.

## Container releases

The [Flint package](https://github.com/orgs/anaregdesign/packages/container/package/flint) on GHCR includes the Go server and Web UI for Linux amd64 and arm64. The [Worker package](https://github.com/orgs/anaregdesign/packages/container/package/flint-worker) runs independently on the same platforms. Run the Server and Worker from the same release. Configure [private HTTP probes](docs/health.md) separately from the application port on both roles. For command delivery and document TTL, [configure Carabiner v0.8.0](docs/operations.md#configure-carabiner), provision four [Whistle Push subscriptions](docs/operations.md#configure-whistle) and follow the [cutover procedure](docs/operations.md#deploy-the-public-identity-contract).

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
- [Administration](docs/administration.md) covers roles, [client management](docs/client-administration.md), [audit inspection](docs/admin-storage.md) and [language selection](docs/localization.md).
- [Configure Whistle](docs/operations.md#configure-whistle) and [troubleshoot delivery](docs/operations.md#delivery-and-cleanup) cover the four subscriptions, SMTP health and Redrive.
- [Configure Flint](docs/configuration.md) lists the environment variables. Flint takes no arguments.
- [Provision Flashlight](docs/flashlight.md) and [operate Flint](docs/operations.md) cover storage, account administration and recovery.
- [Architecture](docs/architecture.md) and [Web development](web/README.md) describe the code and build.
- [External specification](docs/external-specification.md) and [verification](docs/verification.md) distinguish the Lean model from implementation checks.

Build Server and Worker against the published Core tag in their `go.mod` files. Release Core first when it changes, verify it from a fresh module and update both consumers. The Docker builds use the same checksummed modules. Use a temporary workspace only for local development.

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
scripts/check-probes.sh
(cd web && bun install --frozen-lockfile && bun run typecheck && bun run build && bunx playwright install chromium webkit && bun run e2e && bun run e2e:integrated && bun run e2e:integrated --browser=webkit --grep @issuer-origin)
(cd sdk/typescript && bun install --frozen-lockfile && bun run test)
bun test deploy/kubernetes/manifest.test.ts
FLINT_TEST_OTHER_NAMESPACE=preview scripts/flashlight-test.sh
FLINT_NAMESPACE=ci scripts/flashlight-test.sh scripts/local.sh scripts/compose-smoke.sh
```

Run the [scale checks](docs/scale.md) on fresh fixtures with Docker, Go,
Python 3 and OpenSSL 3. Select one of `1x2`, `2x2`, `2x9` or run all
three in sequence. Each profile specifies worker replicas and event
partitions. The last also uses nine Hitch Store leaders. Set
`FLINT_TEST_SERVER_IMAGE` and `FLINT_TEST_WORKER_IMAGE` to published
image digests for release checks. To isolate simultaneous test networks,
set `HITCH_FIXTURE_SUBNET` to a free private /27.

```sh
FLINT_NAMESPACE=ci scripts/scale-smoke.sh all
```
