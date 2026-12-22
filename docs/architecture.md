# Repository architecture

Flint uses one repository, three peer Go modules, one browser application and separate Server and Worker images. A deployment can run multiple replicas behind one issuer URL. Each Server replica serves the same UI and protocol endpoints and shares durable and short-lived state through Flashlight.

[Issue #58](https://github.com/anaregdesign/flint/issues/58) records the split into independently deployed services. [Issue #67](https://github.com/anaregdesign/flint/issues/67) assigns delivery scheduling and retry policy to Whistle. [Issue #82](https://github.com/anaregdesign/flint/issues/82) moves command admission to the Server and all asynchronous execution to the Worker.

## Layout

```text
flint/
├── .github/
│   └── workflows/{ci,verify,publish-image}.yml
├── core/
│   ├── go.mod
│   ├── identity/ commandwire/ flashlightstore/ config/ teststore/
│   ├── oidc/ webauthn/ outbound/ smtptls/
│   └── client/ examples/relyingparty/
├── server/
│   ├── go.mod
│   ├── cmd/{flint,flint-init,flint-checkpoint}/
│   ├── internal/{config,externaloidc,httpserver,metrics,whistle}/
│   └── integration/
├── worker/
│   ├── go.mod
│   ├── Dockerfile
│   ├── cmd/
│   └── internal/
├── sdk/typescript/
├── web/
│   ├── app/
│   │   ├── root.tsx
│   │   ├── routes.ts
│   │   ├── routes/
│   │   ├── components/{authentication,account,administration,shared}/
│   │   ├── lib/client/
│   │   │   ├── usecase/
│   │   │   └── infrastructure/{api,browser}/
│   │   └── styles/
│   ├── public/
│   ├── e2e/
│   ├── package.json
│   ├── bun.lock
│   └── react-router.config.ts
├── formal/
│   ├── Flint/
│   ├── Flint.lean
│   ├── Verify.lean
│   ├── lakefile.toml
│   └── lean-toolchain
├── docs/{external-specification,verification,architecture,configuration,operations,flashlight,integration}.md
├── deploy/{compose,kubernetes}/
├── scripts/
├── Dockerfile
├── .dockerignore
├── .gitignore
├── AGENTS.md
└── README.md
```

The service follows [Flashlight](https://github.com/anaregdesign/flashlight)'s division between the command, internal packages and deployment assets. [Hitch](https://github.com/anaregdesign/hitch) separates its gateway, Store and public SDK. Flint consumes the existing Flashlight SDK. Its public [Go and TypeScript clients](clients.md) depend only on the issuer protocol. As in [Tarp](https://github.com/anaregdesign/tarp), keep verification and documentation next to the code and unit tests beside the files they cover.

## Module and process boundaries

Server and Worker each import Core. Run the initializer offline before starting the replicas. Neither serving role owns durable state, scans for work or needs to stay alive after a request. Run CI in each module. The Go RP client is published from `core/client`.

### Delivery

1. The Server selects a single write destination per request. A synchronous change commits in Flashlight. An [asynchronous operation](commands.md) uses Flashlight only for reads and checks. The Server publishes one sealed `flint.command.v1` message directly to Whistle with the guarded changes, policy charges, deadlines and required effects. This rule also covers middleware, session activity and audit writes.
2. Whistle durably accepts the message and sends authenticated HTTP Push on one of [four subscriptions](operations.md#configure-whistle). The Worker validates the route, issuer, history, operation and publication. It checks the current versions and deadlines, then commits the business change, any charges and the operation result together in Flashlight. Redelivery resumes from that result. A suspension takes effect at application, which may follow HTTP 202.
3. The Worker claims each external call, rechecks the destination and records success. Each cleanup page advances its cursor atomically with the deletions. A Push can confirm one delivery or page. With work remaining, durable progress permits HTTP 409 with `Whistle-Continue`. Only durable completion permits HTTP 204. Whistle retains the same publication for further attempts and Redrive. A crash after SMTP acceptance can duplicate mail.
4. Flashlight reclaims eligible expired records using [document TTL](operations.md#configure-carabiner). Flint still checks exact logical deadlines. Operation results and open obligations remain durable. Whistle governs scheduling, delivery history and dead letters. Neither product calls the other. Searchlight is independent, and Carabiner hosts the products without an application-level workflow.

Both services can [scale to zero](operations.md#scale-to-zero) between requests. Only Whistle needs the Worker URL. There is no Server-to-Worker call, periodic Push or startup delivery scan. The Server can briefly read the matching operation result inside the original request, for example before releasing a session. It starts no background task.

## Go server

`cmd/flint` calls `config.LoadRuntime()` first, constructs services explicitly, owns resources and handles signals and exits. The binary always starts in server mode and accepts no arguments. Read [runtime tuning](configuration.md) once at startup. Pass typed settings into constructors.

| Package across the three modules | Responsibility |
| --- | --- |
| `config` | Read the environment, validate values and reject arguments without logging input. |
| `identity` | Own account and credential rules, profiles, subject reservations, sessions, withdrawal, recovery, enrollment grants, issuer settings, command decisions, operation results and execution claims. Keep HTTP and SDK types outside this package. |
| `oidc` | Manage operator and account-owned clients, credentials and consent. Validate protocol requests, implement Discovery, authorization, token exchange, UserInfo, JWT signing and JWKS publication. Delegate identity decisions to `identity`. |
| `externaloidc` | Discover the configured provider, exchange a code and verify fresh external credentials for an explicit binding. |
| `webauthn` | Validate registration and assertion evidence for passkeys. |
| `flashlightstore` | Implement identity persistence through the Flashlight Go SDK. Own document encodings, guarded operations and storage error mapping. |
| `outbound` | Check resolved destinations for configured SMTP and event destinations. |
| `smtptls` | Validate uploaded SMTP CA bundles and client identities at save time and before delivery. |
| `commandwire` | Seal and authenticate command bytes bound to issuer, history, Namespace, route and operation. |
| `server/internal/whistle` | Publish to the Whistle Remote SDK and use LookupPublish to resolve ambiguous responses within the request. |
| `worker/internal/whistle` | Authenticate Push, validate the delivery and progress, run the command and answer with ACK, Continue or failure. |
| `events` | Deliver signed lifecycle events and back-channel logout to approved RP endpoints. |
| `mail` | Render mail in the queued language and use the verified TLS mode, trust roots, optional client certificate and SMTP AUTH settings selected for the current execution claim. |
| `httpserver` | Route protocol endpoints and UI requests, enforce browser and operator boundaries, authorize administrator transactions, select language, serve assets and handle readiness. |
| `metrics` | Expose Prometheus metrics without personal data or unbounded identifiers in labels. |

The [identity transaction](../core/identity/store.go) assembles guards, writes and receipts against the consumer's Store interface. The [encrypted adapter](../core/identity/encrypted.go) protects each record before the Flashlight SDK sees it. The in-memory teststore is excluded from the image.

### Persistence boundary

Operations such as `ActivateAccount`, `RecoverAccount`, `AllocateSubject`, `RedeemAuthorizationCode` and `DeleteAccount` express complete decisions. For example, redemption must check the live grant, client and account and commit consumption, the spent record, token and receipt together. Map the guards and effects of each atomic change to one Flashlight `Apply`. On a definite conflict, re-read and revalidate. Reconcile an unknown outcome using the receipt before deciding how to proceed. Never blindly retry.

Resolve the Namespace name in `config` and bind one `sdk.Namespace` in `flashlightstore` at startup. All reads, index probes, pages and guarded batches use this handle. The collection name is independent of Namespace selection. Keep Flashlight SDK imports in `flashlightstore`. Use the [same Carabiner origin](carabiner.md) for both Remote SDKs. Use separate outbound mTLS identities for the Document and Whistle APIs. Only Flashlight accesses the issuer’s Hitch Keyspace. Whistle uses its own Keyspace on the same local cluster. Keep Hitch and Tarp out of Flint's module graph. The [persistence contract](external-specification.md#flashlight-persistence-contract) specifies the backend versions, isolation, capacity checks and recovery requirements.

The adapter uses the SDK's Go type aliases for `MapValue`, `Value`, `Range`, `Scalar`, their `oneof` variants and `CommitOutcomeUnknown`. These names refer to the original generated types, so the adapter passes them directly to the SDK. It still uses the Go Protobuf runtime for timestamp validation and encoded size checks.

Only [the RPC test](../core/flashlightstore/rpc_test.go) imports the generated Flashlight messages and Connect handler. It runs a DocumentService to check Namespace routing and a wire error after a replica loses its registration. This test keeps `github.com/anaregdesign/flashlight/pb` as a direct requirement in [go.mod](../core/go.mod).

## Web application and image

Use Bun and React Router Framework Mode in SPA mode (`ssr: false`) with the [React Router architecture](https://github.com/anaregdesign/react-router-clean-architecture). Keep route modules for login, signup, email verification, recovery, consent, account, profile and passkeys thin. Delegate browser interactions from `clientLoader` and `clientAction` to client use cases. Isolate API calls and browser APIs such as WebAuthn under `lib/client/infrastructure`. Go makes all authorization decisions.

The Server multi-stage Dockerfile builds the browser assets with Bun and the binary with Go. Its default entry point is /flint. The same image provides /flint-init and /flint-checkpoint for isolated maintenance. Go serves them from the same origin. Reserve OIDC endpoints, `/.well-known/` and API routes before matching UI navigation. The optional [health listener](health.md) runs on a separate private port. Only recognized UI routes may fall back to the SPA document. An unknown API path or missing asset must retain its HTTP error.

- **Sign-in.** Direct sign-in and OIDC account selection share a discoverable passkey prompt. The issuer verifies the selected credential before replacing the session. Sign-in never queries accounts by email.
- **Registration.** Only completion of the first passkey for signup or administrator setup can supply `initial_profile`. The server independently validates `locale` and `zoneinfo` and commits any valid preferences with activation. Recovery and subsequent passkeys leave them alone.
- **Profile pictures.** The authenticated account response includes a stable drawing seed derived from the random account ID with a keyed digest. The browser renders a geometric SVG locally. For an explicit picture preview the browser requests the HTTPS URL directly with `no-referrer`. The SPA Content Security Policy permits `img-src 'self' https:`. The image host sees the browser request. Flint never fetches the external URL. A separate [upload](platform.md#uploaded-pictures) stores a private, re-encoded thumbnail.
- **Registration terms.** Public `GET /api/terms` supplies the published translations and fallback language. An empty publication selects the [bundled templates](../web/app/lib/client/usecase/standardTerms.ts). The Web UI offers a retry on read failure. `GET /api/admin/terms` additionally returns a version. `POST /api/admin/terms` checks that version and a fresh administrator proof, then commits the full publication and audit event together. [Publishing and reset](operations.md#publish-registration-terms) are independent of OIDC consent.

Use Compose for local integration and Kubernetes for replicated deployments. Replicas share pending flows, sessions, grants, consent and permanent allocations. A browser can continue on any healthy replica without sticky sessions. Deployments must pass [the same environment settings](configuration.md) to each replica.

## Local development and production

Development stays local for now ([Issue #8](https://github.com/anaregdesign/flint/issues/8)). Anareg's first choice for production is `id.anareg.design`. The production name is provisional and applies only to Anareg. Each self-hosted deployment chooses its own issuer.

| Setting | Local development example | Anareg production candidate |
| --- | --- | --- |
| Web UI, server and expected WebAuthn origin | `https://localhost:8443` | `https://id.anareg.design` |
| OIDC issuer (`iss`) | `https://localhost:8443` | `https://id.anareg.design` |
| WebAuthn RP ID | `localhost` | `id.anareg.design` |
| Discovery URL | `https://localhost:8443/.well-known/openid-configuration` | `https://id.anareg.design/.well-known/openid-configuration` |

Use one HTTPS origin for Flint per environment. The Web UI, browser API and OIDC endpoints share it. Example paths are `/login`, `/api/*` and `/authorize`, respectively. Clients obtain the actual protocol endpoints through [OIDC Discovery](https://openid.net/specs/openid-connect-discovery-1_0.html#ProviderConfigurationValidation).

The configured issuer, Discovery `issuer` and ID token `iss` must match exactly. Validate the full WebAuthn origin, including any nonstandard port. The [RP ID](https://www.w3.org/TR/webauthn-3/#rp-id) contains only the host.

### Environment isolation

- Publish the local service on loopback and use a certificate for `localhost` trusted by the development browser and OIDC clients. Port `8443` is illustrative. Keep the chosen port consistent across the issuer, origin and Discovery URL. Local work requires no public DNS or production credentials.
- Use development-only signing keys, client registrations, test accounts, passkeys and a dedicated Flashlight Namespace and development Carabiner origin. Keep the Flint session cookie host-only. Run only trusted services on the same host because [cookies are shared across ports](https://www.rfc-editor.org/rfc/rfc6265.html#section-8.5).
- Register each client's exact redirect URI. Use distinct callback hosts under your control. Test [public identity](external-specification.md#public-identity) by comparing validated subjects after approving each client. Verify that a new client cannot silently obtain the identifier.
- Before [production enrollment](external-specification.md#operations-and-release-acceptance), confirm the final hostname, DNS and TLS, then fix the issuer URL and RP ID. Keep production enrollment independent of local accounts and credentials. Clients identify users by `(iss, sub)` and passkeys are scoped to their RP ID.

## Tests and proof ownership

| Lean modules | Implementation checks |
| --- | --- |
| `Startup` | Test Namespace selection, environment parsing and diagnostics in `config`, then check process startup in `cmd/flint`. |
| `Account`, `Identity`, `UserData` | Exercise lifecycle, public subjects, minimal storage and claim disclosure in `identity`. |
| `Login` | Check discoverable assertions, account selection and session preservation after failure in `identity`, `httpserver` and Playwright. |
| `UserInfo` | Check token lookup, current registration, per-client consent and replay revocation across `identity`, `oidc` and `flashlightstore`. |
| `SharedIssuer`, `Admission` | Test the deployment marker and shared mail limits in `identity`. The server-side application example under `examples/relyingparty` owns local membership and freshness checks. The issuer never imports it in production. |
| `Connection`, `SelfService` | Test claim permissions, client disconnect, session controls, protection and operator recovery in `identity`, `oidc`, `httpserver` and Playwright. |
| `Session` | Check prompts, consent and both deadlines in `identity` and `oidc`. |
| `Allocation`, `Apply` | Exercise Namespace isolation, guards, contention and reservations in `identity` and `flashlightstore`. |
| `Exchange` | Test grant binding, single use, replay and uncertain outcomes across `identity`, `oidc` and `flashlightstore`. |
| `Flow` | Run cross-replica scenarios against a real Flashlight backend under `server/integration`. Drive browser flows with Playwright in `web/e2e`. |
| `Administration`, `AdminStorage` | Exercise first activation, concurrent administrator changes, session invalidation, encrypted pagination, audit and read-only mail visibility in `identity` and `httpserver`. |
| `Command`, `CommandAdmission` | Check admission after an uncertain response, attempt claims, deadline checks, route binding and recovery in `identity` and `whistle`. Exercise delivery with the [Compose smoke test](../scripts/compose-smoke.sh). |
| `ClientAdmin`, `Developer` | Check live registration, immutable application ownership, one-time secrets and revocation in `oidc` and across replicas. |
| `Localization` | Check negotiation in `httpserver`, queue retention in `identity`, MIME messages in `mail` and browser switching in Playwright. |
| `Terms` | Check concurrent publication and reset in `identity`, public and administrator responses in `httpserver`, and translation fallback in Playwright. |

The [verification record](verification.md) explains which properties Lean proves. Run Go checks independently of the Lean audit. CI runs Go, browser, container and Lean checks separately. [Release tests](external-specification.md#operations-and-release-acceptance) also require deployment-specific evidence.
