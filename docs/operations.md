# Operating Flint

Use the [disposable Compose deployment](../deploy/compose/README.md) for development. The [Kubernetes example](../deploy/kubernetes/README.md) illustrates two replicas. Neither supplies production storage, backup service, gateway or trusted administrator identity.

## Start and monitor

1. Provision a [dedicated Flashlight Namespace](flashlight.md#provision-an-issuer). Mount protected credentials read-only. Use [role-specific runtime settings](configuration.md#process-settings). Keep clocks synchronized and stop dispatch on clock anomalies. [Configure Whistle](#configure-whistle). Run the Server image once with entry point `/flint-init` before enabling any writer. Require exit status zero.
2. Start `/flint` and `/flint-worker` as independent services, each without arguments. On each replica set `FLINT_HEALTH_ADDR` to enable [private HTTP probes](health.md) on a dedicated port. Use `GET /livez` for process liveness and `GET /readyz` for access to the current Namespace history and OIDC policy. Do not forward this port to the public issuer or Push clients. Success is HTTP 204. An old replica can remain live after losing readiness. Drain it. Verify Whistle admission and SMTP delivery separately.
3. Restrict `/operator`, `/operator/operation` and `/metrics` to a private management network. Keep the original HTTPS host. Use `Authorization: Bearer <operator-token>` for account administration and a separate `Authorization: Bearer <metrics-token>` for `GET /metrics`. Both reject browser Origin headers. Give the collector only the metrics credential. Private probes are excluded from the application HTTP counter.
4. Disable logging of query strings, fragments, authorization headers, idempotency keys, operation receipts, cookies, payloads and credentials at all intermediaries. Protect backups and give operators individual identities and access logs outside Flint. Coordinate policy changes and [signing key rotations](integration.md) with a readiness check on each replica. Drain before SIGTERM. Allow at least 30 seconds for shutdown.

## Scale to zero

Deploy the Server and Worker as separate Cloud Run services with [zero minimum instances](https://docs.cloud.google.com/run/docs/configuring/min-instances). Keep Whistle delivery and Flashlight maintenance available independently. The Kubernetes example uses fixed replica counts. The Compose smoke test stops containers explicitly. Verify actual idle scaling in the target environment.

1. After offline initialization, configure [managed ingress](configuration.md#managed-ingress) and the [container port](https://docs.cloud.google.com/run/docs/container-contract) on each service. With port 8080 set `FLINT_LISTEN=:8080` on both. Use `FLINT_TLS_TERMINATION=ingress` on the Server. Preserve the issuer host, restrict administrative paths and enforce request limits at the edge. Verify mTLS access to the private Carabiner origin from a new instance.
2. Keep the Worker private. Grant [Cloud Run Invoker](https://docs.cloud.google.com/run/docs/authenticating/service-to-service) on the Worker only to the service account used by Whistle. Enable `FLINT_PUSH_AUTH=ingress` only with that enforced identity boundary. For each [Push route](#configure-whistle), set `push.endpoint` to the Worker service URL plus the route path, `push.audience` to the service URL alone and `push.timeout` to `20s`. Omit `push.token_file`. Verify [ID token generation](https://github.com/anaregdesign/whistle/blob/server/v0.16.0/docs/configuration.md#push-authentication) from the Whistle host. Confirm unauthenticated calls fail and the ingress preserves progress and response headers.
3. Disable synthetic requests that would keep either service active. With an empty queue, confirm no recurring deliveries and observe both instance counts reach zero. Submit a signup and verify the first request starts the Server, Whistle starts the Worker and the confirmation arrives. Exercise retries and multi-step Continue across cold starts. Verify both services can return to zero after the queue settles.

## Deploy the public identity contract

Select Server and Worker images from the same release. Test a transient delivery failure, verify that Whistle retries the original publication and confirm that a replay cannot reuse a live claim.

For an existing issuer, fence new submissions first. Preserve the original release and data until every previously accepted format has drained. Inventory legacy Outbox rows, in-flight publications, unsettled attempts, dead letters and outstanding deletions. Complete or reconcile each using the matching release. Then stop all old writers and collectors before transferring data to a new TTL-enabled Namespace. The initializer rejects legacy mail, event and purge rows. There is no automatic job conversion. Keep a compatible consumer for outstanding commands during rollback and never mix generations on a subscription.

For a fresh issuer, follow these steps.

1. Provision fresh storage, issuer URL, history and keys. Register the issuer Namespace and complete routing manifest. Use new [Whistle topics](#configure-whistle) dedicated to this issuer.
2. Review registration terms in all supported languages. Explain that all connected clients can match users by public ID. Have applications register again, discard stale sessions and verify the new issuer and audience. Use independently authenticated account linking when needed.
3. Configure the current [client file](integration.md#operator-managed-clients), [Whistle routes](#configure-whistle) and deployment settings. Run `/flint-init` offline. Only publish traffic after both readiness checks pass. Check Discovery for the single public subject type. Test self-service registration, explicit first approval, secret rotation and application revocation from separate replicas. Review issuer limits before opening registration.
4. For subsequent file revision changes within the same format, stop writers and drain in-flight deliveries before reinitializing. The initializer checks the roster, reconciles client and signing policy and checks for legacy jobs. Reconcile outstanding work separately before a [restore](#backup-and-restore). An interrupted initialization can resume under the same target while fenced. Do not downgrade or run mixed versions.

## Account administration

Use a trusted non-browser HTTPS client to send a JSON object to `POST /operator`. Provide the management credential through a protected secret store. Keep it out of command lines and logs. A Flint session, including an administrator session, cannot authorize this endpoint.

| `action` | Additional field | Effect |
| --- | --- | --- |
| `bootstrap` | `email` | Start trusted provisioning after independently verifying the address and entitlement. Returns a pending `id` and one-use `grant`. |
| `lookup` | `email` | Resolve the verified owner to an ID and status. Verify the intended ID before making a change. |
| `recover-protected` | `account` | Independently verify the owner of an active ordinary account with email recovery locked. Use the same delivery page as administrator recovery. |
| `recover-admin` | `account` | Issue a replacement grant for an active administrator only after independent, non-email identity checks. |
| `suspend` | `account` | Block access and invalidate old credentials for session and token authorization by advancing the security epoch. |
| `reinstate` | `account` | Permit fresh sign-in with the retained passkeys. Old sessions stay invalid. |
| `delete` | `account` | Permanently retire this ID, release the address and remove the profile and credential material. A new signup receives an independent identity. |
| `audit` | None | Read up to 20 retained audit records ordered by descending expiry. This bounded view is for inspection. |

For `suspend`, `reinstate` and `delete`, choose a fresh `Idempotency-Key` before sending the request. Use 16–64 ASCII letters, digits, underscores or hyphens. Retain the returned key, `Flint-Operation-Receipt` and `Flint-Operation-Status` securely. HTTP 202 means Whistle has accepted the command. **A suspension blocks access only after application.** Check `POST /operator/operation` using the operator credential and the two headers `Idempotency-Key` and `Flint-Operation-Receipt`. The corresponding browser endpoint `POST /api/operation` requires the original live session and normal browser protections. Public signup and recovery expose no account-specific status.

| Result | Interpretation |
| --- | --- |
| `applied` | The guarded business change committed. Required effects may still be outstanding. |
| `completed` | All mandatory effects are confirmed. Whistle may still be awaiting the ACK. |
| `rejected` | The Worker recorded a refusal. Check current authority and state before any new request. |
| `unknown` | Evidence is absent or does not match. Check the operation and delivery history before acting. |

Deliver a grant via an independently authenticated channel to the verified person. Use `/setup#grant=<grant>` for the first administrator or `/verify-email?purpose=admin#grant=<grant>` for independent recovery. For a disposable test issuer use the [local setup helper](../deploy/compose/README.md#enroll-the-local-administrator). Only successful activation closes setup. Earlier outstanding bootstrap grants then fail. Never send an administrator recovery grant by email. The recipient registers a passkey and signs in separately. Public recovery cannot replace an administrator's passkeys.

For authors and moderators, enroll two independent passkeys and turn off mailbox recovery under [personal security](self-service.md). Demoting an administrator leaves recovery locked. Document a support channel and independent checks before enrollment. Decline unverifiable requests. For [shared account deletion](shared-issuer.md#deleting-the-issuer-account), keep a restricted case per request and track export, transfer, disposition and follow-up for each service. Close only after all services have responded.

## Administrator console

1. Sign in with a passkey and open `/admin`. Search for another account using its verified email or the reference shown in the console. The Operator's private ID is separate. Verify identity independently before promoting an ordinary user. The target must sign in again. Keep a second verified administrator available. Neither channel can remove the last active one.
2. Review the selected account, operation and affected access. Every change requires fresh passkey verification. For a suspected compromise, suspend access or revoke all existing authority. Terminating a single Flint session leaves other sessions and issued tokens under their own expiry rules. See [account controls](administration.md#account-and-incident-controls).
3. Review [client ownership](integration.md#change-registrations-and-signing-keys) before creating or editing a client. Deliver a newly generated Basic secret directly to the authorized client through a protected channel. If the response is lost, inspect the registration and audit log before rotating again. Issuer signing keys are read-only in the console.
4. Check the audit log by actor, target and action. A lost response may follow a successful change. Inspect the resulting state before making a new request. An outage may prevent recording a rejected change. Alert on increases in `flint_audit_failure_total` and review deployment health.

The dashboard combines [rolling counts](admin-storage.md#bounded-discovery) from Flashlight with process counters that reset on restart. Continue partial pages, including empty ones. The console reports readiness only after validating a live session against storage. Login totals count completion attempts with a live login challenge. The private Server metrics endpoint reports local traffic and rate limiting. Check **System** for the latest persisted SMTP observation and timestamp across Workers in this history. SMTP status starts as unknown. Use Whistle for command backlog, retries and delivery history. A pending-mail view of Flashlight cannot establish the state of Whistle commands.

### Change the service name and theme

1. Open **Administration → Appearance** at `/admin/appearance`. Enter a [display name](configuration.md#display-name-validation) and choose a theme. Check the sign-in preview in any supported language. **Discard changes** restores the values you loaded.
2. Choose **Verify and save** and verify your passkey. The issuer stores both settings together in Flashlight. All replicas use the saved settings without a restart. If another administrator saved first, reload the page, review the current settings and reapply any changes you still want.
3. Open a fresh sign-in page to check the result. The new name also appears in new passkey registration prompts. Existing passkeys keep working. The issuer URL, RP ID, client names, accounts and public subjects stay the same.

### Publish registration terms

1. Open **Administration → Terms of service** at `/admin/terms`. Review the data-use notice and full terms in **Registration preview**. The standard edition ships in Japanese, English, Spanish and French. Check each translation against the service you operate, including recovery, profile defaults, claim sharing, important notices and account deletion. Use **Important notice** to [publish an account notice](account-center.md#important-notices). Arrange separate delivery for inactive users.
2. To publish your own edition, choose **Customize this version** for a language. Add the operator’s name and contact details. Use plain text up to 16 KiB of UTF-8 per translation. Switch languages to edit and preview each version. The selected fallback language must have text. A missing translation displays that language from the same edition with a notice. The short data-use notice remains part of the Web UI.
3. Choose **Verify and save** and confirm with your passkey. All languages publish together. If another administrator saved first, copy your draft, reload the editor and reconcile the changes. Check a fresh `/signup` page for the result. A failed terms lookup offers **Retry**. Check `GET /api/terms` and storage access before resuming public enrollment.
4. Review the templates again after upgrades. The built-in terms follow the service name and Web release. Saved custom text survives upgrades and needs a manual review after a rename. **Restore standard terms** removes all custom translations after verification. Keep a copy if you may need them again.

Registration displays the terms before the first confirmation email and before passkey creation. Viewing them creates no acceptance record and grants no client permissions. Publishing a custom edition requires [explicit acceptance](account-center.md#terms-decisions) for app sign-in or refresh. The issuer preserves custom editions and their acceptance history. Include both in backup and restore checks.

### Change mail settings

Open **Administration → Mail settings**. Choosing a preset fills the form and clears any pending password, custom CA and client certificate and key. It makes no SMTP connection. Select the preset before entering credentials.

**Gmail**

1. Turn on 2-Step Verification and generate a dedicated [Google app password](https://support.google.com/accounts/answer/185833). Some accounts restrict app passwords. Flint does not support OAuth-only SMTP accounts.
2. Enter the Google mailbox as the From address and choose **Use Gmail settings**. Check that the username is the full Google email address. The preset selects `smtp.gmail.com`, port 587, STARTTLS, TLS 1.2 or later, system CAs, AUTH PLAIN and no client certificate. Enter the app password without display spaces. Keep your normal Google password private.
3. If your network requires [implicit TLS](https://developers.google.com/workspace/gmail/imap/imap-smtp), select it and check port 465 before entering the password. Gmail needs no uploaded certificate.

**Google Workspace SMTP Relay**

1. Check the [organization’s relay rules](https://knowledge.workspace.google.com/admin/gmail/advanced/route-outgoing-smtp-relay-messages-through-google) for allowed senders, outbound IP addresses and required SMTP authentication. Check each replica’s egress address when using IP restrictions.
2. Choose **Use Google Workspace SMTP Relay**. It keeps the From address and display name, sets `smtp-relay.gmail.com` on port 587 with STARTTLS, TLS 1.2 or later, system CAs and no client certificate. It selects AUTH PLAIN and leaves both credential fields empty.
3. Enter the approved username and password separately. Changing the sender keeps this username. If the organization authorizes the source IP alone, choose **No SMTP AUTH**. Keep TLS and server certificate verification enabled.

**Other relays**

- Choose STARTTLS or implicit TLS to match the relay. For password authentication choose PLAIN or LOGIN as advertised by the server after TLS. Choose **No SMTP AUTH** for relays that rely on the network or a client certificate alone.
- For a private CA, choose **Custom CA bundle only** and upload the PEM CA certificates. This replaces the trust pool for SMTP. The host must match the server certificate. A private network address still requires the [startup endpoint](configuration.md#smtp-defaults-and-overrides).
- For mutual TLS, upload a dedicated SMTP client certificate followed by any intermediates and a separate matching unencrypted private key, each in PEM format. Each file must be at most 32 KiB. The relay must request the certificate. Keep issuer and Flashlight keys separate.
- When changing the host, port, TLS mode or trust source, or uploading a replacement CA bundle, re-enter any password and upload any client identity you still need. Re-upload a custom CA bundle when changing host or port.

Choose **Verify and save** and verify with a passkey. Saving only commits the settings. Test delivery using a mailbox you control. If a message is delayed, follow the [delivery checks](#delivery-and-cleanup). **Restore startup settings** removes all overrides, including the saved password, CA bundle and client key pair, after another passkey check.

Each queued message retains its sender, [language](localization.md) and original deadline. Empty sender names follow the service name at enqueue. Review pending deliveries before changing relays. Each new claim uses the current relay and credentials. Check that the relay accepts the original sender. An in-flight delivery may still use the previous settings.

## Configure Carabiner

The fixture pins [Carabiner v0.8.0](https://github.com/anaregdesign/carabiner/releases/tag/v0.8.0) by its [qualified immutable digest](../deploy/compose/README.md#rpc-only-carabiner-qualification) and selects a separate Flashlight TTL worker. For upgrades, select a release compatible with the chosen Flashlight and Hitch versions. Set `FLINT_CARABINER_URL`, `FLINT_CARABINER_CA_FILE` and `FLINT_NAMESPACE` on every Flint role. Use distinct mTLS identities for Document and Publish. Configure matching names through `FLASHLIGHT_NAMESPACES` and `WHISTLE_NAMESPACES` with separate Keyspaces and grants. Searchlight is independent of this path. Carabiner adds no command routing, storage or callback.

At **Flashlight initialization** set `FLASHLIGHT_TTL_COLLECTIONS='["flint"]'` for each issuer. The Collection name stays `flint` even when the Namespace name changes. [Flashlight server v0.22.0](https://github.com/anaregdesign/flashlight/blob/server/v0.22.0/docs/document-ttl.md) records this policy in a fresh v6 manifest. A v5 manifest has TTL disabled and rejects selected writes. Changing a runtime variable cannot enable TTL on existing storage. Test the policy with a disposable document through the actual endpoint. Replace one RPC replica and check the same account and publication evidence through its peer.

With RPC-only Carabiner v0.8.0, select a separate Flashlight worker with `CARABINER_MODE=worker`, `CARABINER_WORKERS=flashlight`, `FLASHLIGHT_WORKLOADS=ttl`, `FLASHLIGHT_NAMESPACES='["flint"]'` and the authorized `FLASHLIGHT_HITCH_*` credentials. Use the actual issuer name in the plural Namespace list. Singular `FLASHLIGHT_NAMESPACE` belongs to initialization. Only `all` prefixes worker product settings with `WORKER_`. Worker mode rejects RPC listener and TLS listener settings; do not copy them from `serve`. Candidate and public-image checks passed as recorded in the [qualification runbook](../deploy/compose/README.md#rpc-only-carabiner-qualification); this is not evidence of a retained deployment's migration.

Before upgrading a retained deployment, qualify the candidate, then pin and verify the actual released immutable image with the same worker settings. Start its TTL worker against the existing Namespace before removing the last older collector. Keep the Hitch bootstrap policy, retained disks, Namespace grants and client identities unchanged. On rollback restore the previous serving image and its matching worker settings together; bring its collector back before stopping the replacement TTL worker. Never rerun initialization, roll back to initialization Jobs, or derive deletions from `expiry_ms`. Preserve existing polling mode and disabled Whistle periodic/assignment ticks. A live Topic migration is outside this procedure.

## Configure Whistle

Use the [Whistle configuration guide](https://github.com/anaregdesign/whistle/blob/server/v0.16.0/docs/configuration.md) and [disposable example](../scripts/local-whistle.sh). Whistle and Flashlight use dedicated Keyspaces on the same three-Store Hitch cluster in the fixture. Do not reuse the issuer Keyspace. Configure one Push subscription on each source. Give each subscription a private redrive topic with a matching group and partition count.

| Source | Subscription | Worker path | Purpose |
| --- | --- | --- | --- |
| `flint.mail.auth` | `flint.mail.auth.worker` | `/push/mail.auth` | Commands requesting authentication links, including signup and recovery |
| `flint.mail.notification` | `flint.mail.notification.worker` | `/push/mail.notification` | Other mail commands, including sign-in alerts |
| `flint.events` | `flint.events.worker` | `/push/events` | Lifecycle commands, including RP events and back-channel logout |
| `flint.purge` | `flint.purge.worker` | `/push/purge` | Account deletion, including consent and terms cleanup |

Publish one command on one route, even when a single request requires several effects. A deletion stays on `flint.purge` throughout. Enable `max_continuations: 65535` for **every** subscription. Preserve the request header `Whistle-Progress` and the response header `Whistle-Continue`. Disable scheduled notifications, gateway retries and request replay. Use a private [authenticated ingress](#scale-to-zero) or [distinct bearer tokens](configuration.md#process-settings) over HTTPS. Only the Server holds the mTLS publisher key. Keep Whistle operator credentials outside Flint. Deny Discard for purge work.

Set the Push timeout to 20 seconds, including network and cold-start time. The Worker respects earlier deadlines and reserves 250 ms for the response. SMTP and RP delivery need at least five seconds to claim the effect and more than five seconds to begin I/O. Monitor available and remaining time in Worker logs. Size partitions, `max_in_flight`, retry limits and delays for relay quotas and downstream contention. See the [per-route settings](../deploy/kubernetes/README.md#prepare-the-issuer). The [Compose smoke test](../scripts/compose-smoke.sh) alone limits events to two attempts with a fixed three-second delay to exercise dead letters and Redrive.

## Delivery and cleanup

The Server writes each [asynchronous operation](commands.md) only to Whistle. Worker execution begins on authenticated Push. No Server or Worker process needs to remain alive between requests.

1. **Confirm admission.** If Publish is ambiguous, the Server uses LookupPublish on the same Namespace, topic and ID. A hit alone cannot confirm payload identity. Only confirmed absence permits a second submission of the same bytes inside the original request, with the full RPC budget strictly inside the seven-day deduplication window. Preserve uncertainty if evidence is missing. Never issue a fresh ID just to bypass a conflict.
2. **Trace the original publication.** Use Whistle GetSubscription, GetEvent, delivery history and dead letters to investigate lag and failure. Pause new reservations with SetPaused and drain active attempts before fencing the Worker. Track accepted but unapplied suspensions separately. The [RP revocation deadline](shared-issuer.md#revocation-deadline) starts at application.
3. **Check progress.** Each confirmed delivery or deletion page advances durable progress. HTTP 409 with a larger checkpoint in `Whistle-Continue` requests another Push of the same publication. HTTP 204 requests ACK only after durable completion. Every timely 2xx can settle delivery. Prevent intermediaries from converting failures or Continue into 2xx. If broker progress exceeds durable progress, isolate and investigate the affected history.
4. **Check the destination.** A failed or expired required effect remains unconfirmed. The latest SMTP observation cannot identify an individual message. Check the relay before any manual resend. A crash after SMTP acceptance and before confirmation can duplicate mail. Links remain single-use.
5. **Resolve dead letters.** Correct the cause and Redrive the original eligible publication. Redrive preserves progress and cannot restore expired authority. A dead letter never rolls back an applied change. Investigate rejected commands and expired destinations individually. Never expire or discard deletion work. Verify all deletion pages even if another effect is blocked.

Flashlight TTL reclaims explicitly selected disposable versions at or after their deadlines. Physical removal may lag. Flint rejects expired authority at use. Monitor capacity for permanent reservations, tombstones and operation results, which remain protected from TTL. Guarded cleanup after account deletion runs in pages of up to 20 client IDs or terms records. Audit events retain opaque actor and target references, action, outcome and time.

Monitor login completions, rate limits, SMTP health, Whistle backlog, retries and dead letters by subscription. Alert on delayed recovery delivery. Track Namespace capacity including permanent reservations for interrupted flows. Measure the time until each application rejects a revoked test session. Keep credentials, addresses and subjects out of labels. A 60-second read limit requires each RP to enforce the [shared sign-in contract](shared-issuer.md#revocation-deadline).

## Backup and restore

Use [offline checkpoints](platform.md#offline-checkpoint) to compare the fenced source with a restored copy of the same format. Reconcile staff roles, external bindings, recovery credentials, retained decisions, deletion cases and grant revocations alongside the existing evidence. Pause Whistle reservations and drain in-flight attempts. Stop Flashlight TTL writers for offline comparison or verify an interval with no due records on the isolated copy. The ordinary hosted service continues cleanup while Flint is stopped. A Flashlight checkpoint cannot recover a Whistle publication. Capture independent evidence of queued commands, applied changes, confirmed effects, dead letters and outstanding deletion pages. A new history fences old commands. No automatic republish or conversion transfers them. Reconcile every unfinished obligation, especially deletion, before reopening traffic.

1. Before production, establish independent evidence of all security changes and permanent allocations through the recovery point. Back up the encrypted Keyspace and protect its data key separately. Test recovery of that key. A new data key cannot decrypt the existing Namespace or recover its private mailbox indexes.
2. Stop traffic, isolate the restored cluster and fence **all** writers, including workers. Discard old requests, cursors and cached versions. Reconcile post-snapshot changes from independent records, including deletions, field removals, retired identifiers, connection and consent generations, recovery protection, credentials, suspensions, policy and key changes. A bounded audit view or an earlier snapshot cannot establish continuity. Keep the issuer offline if evidence is incomplete.
3. Keep the issuer and data key unchanged. Set `FLINT_PREVIOUS_HISTORY` to the history in the reconciled Namespace and `FLINT_HISTORY` to a fresh, never-used ID. Use the isolated `/flint-init` command to compare any required trusted checkpoint and change the marker. Successful binding invalidates previous ephemeral authority and fences writers using the previous marker in this Namespace. External fencing is still required for any separate Namespace copy.
4. Remove `FLINT_PREVIOUS_HISTORY` and `FLINT_RESTORE_CHECKPOINT_FILE`, keep the new ID on all replicas and restart. If interrupted after reserving the new history, inspect the marker and resume initialization with the new ID and both one-time variables removed. Verify readiness and rejection of old links, codes, sessions and tokens. Verify retained subjects, revocations and deleted data against independent evidence before admitting traffic. For uncertain requests, reconcile the receipt internally. Never replay an ambiguous grant or restore a prior history ID.

## Publish a container image

1. Choose a commit on `main` with successful CI and Specification runs. Choose an unused stable version such as `v0.1.0`. Use three decimal components without leading zeroes. Keep released tags fixed.
2. Publish `core/$version` from the reviewed Core commit. Verify the exact origin and checksum with `GOWORK=off` from a fresh consumer. Pin that version in Server and Worker. After the consumer update reaches `main` and passes CI and Specification, publish both dependents and verify them from another clean consumer. Publish the image tag last. Use the same version for the client artifact.

   ```sh
   git fetch origin main --tags
   version=v0.1.0
   commit=$(git rev-parse origin/main)
   for module in server worker; do
       test "$(GOWORK=off go -C "$module" list -mod=readonly -m -f '{{.Version}}' github.com/anaregdesign/flint/core)" = "$version"
       git tag "$module/$version" "$commit"
   done
   git push --atomic origin "refs/tags/server/$version" "refs/tags/worker/$version"
   # After verifying both published modules
   git tag -a "$version" "$commit" -m "Flint $version"
   git push origin "refs/tags/$version"
   ```

3. Check the [Publish Flint image workflow](../.github/workflows/publish-image.yml). Only a new matching tag triggers publication. The job verifies ancestry on `main`, authenticates with its scoped GitHub token and publishes `ghcr.io/anaregdesign/flint` and `ghcr.io/anaregdesign/flint-worker` with the exact Git tag. There is no floating `latest` tag. An ordinary branch push, pull request or tag deletion cannot publish an image.
4. The workflow checks the tag's index digest and pulls both Linux images by digest to verify their architecture, source, revision and version. Record each index digest from the job summary. For the first publication, check the package visibility in GitHub and verify a public pull with an unauthenticated client.

   ```sh
   docker --config "$(mktemp -d)" pull "ghcr.io/anaregdesign/flint:$version"
   ```

Publishing an image leaves running issuers unchanged. Each installation needs its own [configuration](configuration.md) and secrets.

## Before launch

Confirm the final issuer, RP ID, trusted DNS, TLS, approved client owners and callbacks, SMTP, service name, administrator verification procedure and client key custody. [Review the registration terms](#publish-registration-terms) for your deployment before inviting users. Set lifetimes, send limits, clock tolerances, retention and recovery objectives. Exercise the [release scenarios](external-specification.md#operations-and-release-acceptance) with the actual gateway, backup mechanism, supported browsers and physical authenticators. Qualify Namespace failover separately. See [implementation coverage](verification.md#implementation-checks) for the local evidence and its limits.
