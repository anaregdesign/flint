# Operating Flint

Use the [disposable Compose deployment](../deploy/compose/README.md) for development. The [Kubernetes example](../deploy/kubernetes/README.md) illustrates two replicas. Neither supplies a production database, backup service, gateway or trusted administrator identity.

## Start and monitor

1. Provision a [dedicated Flashlight database](flashlight.md#provision-an-issuer). Mount protected credentials read-only. Use [role-specific runtime settings](configuration.md#process-settings). Keep clocks synchronized and stop dispatch on clock anomalies. [Configure Whistle](#configure-whistle). Run the Server image once with entry point `/flint-init` before enabling any writer. Require exit status zero.
2. Start `/flint` and `/flint-worker` as independent services, each without arguments. The Worker exposes `/livez` and `/readyz`. For the Server, check `GET /healthz` for process liveness and `GET /readyz` for access to the current database history and OIDC policy. Success is HTTP 204. An old replica can remain live after losing readiness. Drain it. A readiness probe does not test SMTP delivery.
3. Restrict `/operator` and `/metrics` to a private management network. Keep the original HTTPS host. Use `Authorization: Bearer <operator-token>` for account administration and a separate `Authorization: Bearer <metrics-token>` for `GET /metrics`. Both reject browser Origin headers. Give the collector only the metrics credential. The HTTP counter includes probes.
4. Disable logging of query strings, fragments, authorization headers, cookies, payloads and credentials at all intermediaries. Protect backups and give operators individual identities and access logs outside Flint. Coordinate policy changes and [signing key rotations](integration.md) with a readiness check on each replica. Drain before SIGTERM. Allow at least 30 seconds for shutdown.

## Upgrading an existing issuer

When [changing the storage deployment](flashlight.md#changing-the-storage-deployment), verify database registration, the Hitch connection mode and the matching Keyspace grants first. Verify `FLINT_FLASHLIGHT_DATABASE` on all Flint replicas before enabling writes.

Before first startup, stop old replicas and workers. Reconcile existing administrators, including suspended or deleted accounts, and verify current client files and ownership. Follow the [roster migration](admin-storage.md#upgrade-and-restore) and [client registry migration](integration.md#upgrade-from-a-file-only-registry). Use the offline initializer for the first startup. Allow time for a paginated scan of all account records before starting health checks. Keep traffic fenced throughout the census and job conversion. Preserve the resulting marker, client policy and revocation epochs in backups. Never mix old and new writers or downgrade in place.

### Upgrade to v0.8.0

1. From v0.7.0 preserve the database, issuer, keys, history, registrations and independent restore evidence. Review earlier version steps if needed. Stop traffic, drain writers and reconcile outstanding SMTP and RP effects with providers. Pause transport reservations and wait for live attempts before maintenance. A lost acknowledgement can cause a repeat. Take a fenced backup and checkpoint. Never run mixed writers.
2. Provision a fresh Whistle v0.3.0 Keyspace and the four routes below. Upgrade Server and Worker together. Move SMTP delivery credentials to Worker. The RP Go import moves to `github.com/anaregdesign/flint/core/client`.
3. Run `/flint-init` offline with the target files. It fences older markers, checks or creates the administrator census, reconciles file policy, converts old queue rows and seals HistoryV4. Review the migration audit actions `job-convert`, `job-retry` and `job-discard`. Old in-flight notifications may need a retry at the old scheduled time. A new history discards previous notifications and preserves outstanding deletion work. An interrupted scan can resume against the same target while fenced. An ambiguous completion needs inspection before proceeding.
4. Verify both readiness probes, discovery, account and client inventories, a test signup, SMTP, RP delivery and cleanup before enabling traffic. Restart individual replicas freely with matching files. File revision changes require a new fenced initialization. Use a corrected build or an isolated reconciled restore for recovery. Never downgrade the converted database.

### Upgrade to v0.7.0

1. Check the [v0.6.0 prerequisites](#upgrade-to-v060) for older installations. Drain applications and all issuer writers and workers. Back up the data, configuration, keys and independent evidence of permanent allocations and security changes. Preserve the issuer, database, history, client registrations and key material. Leave the two restore variables unset on a normal upgrade.
2. Upgrade the server and Web bundle together. Check mail capacity and [optional configuration](configuration.md#optional-features). Verify each registered service's owner and endpoints. Review any existing custom publication as users will need to accept it at their next authorization. Existing connections subscribe to lifecycle delivery on the next code exchange.
3. Start one isolated replica. The marker advances to HistoryV3 and the client registry to registry-v3. Verify readiness, terms, sign-in, revalidation, subject continuity and the expected client inventory. Never mix versions or downgrade in place. Use a compatible corrected build or follow [restore](#backup-and-restore).
4. Discard earlier application sessions and restart pending sign-ins. Older codes and access tokens lack the new origin binding. Existing issuer sessions keep their deadlines. Check every replica before opening traffic. Test claimed links and live external providers separately before enabling them.

### Upgrade to v0.6.0

Schedule downtime. The first successful bind upgrades the deployment marker. **Do not mix versions or downgrade in place.**

1. Complete [earlier migrations](#upgrade-to-v051) if needed. Drain the applications, issuer and mail workers. Stop all old processes. Preserve the database and independent evidence of security changes and permanent allocations. Keep the same issuer, history, database, indexes, data key, signing keys and registrations. Leave `FLINT_PREVIOUS_HISTORY` unset for an ordinary upgrade.
2. Provision a fresh `FLINT_METRICS_TOKEN_FILE` and switch collectors to it. Set `FLINT_SIGNUP_PAUSED`, `FLINT_SEND_LIMIT`, `FLINT_RECOVERY_RESERVE` and `FLINT_SEND_COOLDOWN` on every replica. Review [mail capacity](configuration.md#mail-admission) and any custom registration terms for the new consent and recovery rules. Upgrade the browser bundle and every participating [application](integration.md#application-sessions).
3. Start one isolated replica. Check readiness and the [deployment marker](shared-issuer.md#upgrade-fence). Stop on any inconsistency. Use a compatible corrected build if needed. Restoring a snapshot requires [independent reconciliation and a new history](#backup-and-restore).
4. Discard previous application sessions and restart pending OIDC requests. Old codes and UserInfo tokens are rejected. Existing Flint sessions retain their deadlines. Subjects remain stable. Legacy approvals require [new confirmation](connections.md#upgrade-from-v051), including for first-party apps. An empty list of connections after migration does not establish that the account has never signed in elsewhere.
5. Check separate operator and collector credentials, sign-in with an existing key, reconnect, claim withdrawal and application revalidation. Start the remaining replicas with the same settings and verify each one before reopening traffic. Keep earlier applications and assets out of service.

### Upgrade to v0.5.1

If upgrading from before v0.5.0, review the [sign-in changes](#upgrade-to-v050) first. Deploy Flashlight Server v0.11.0 with the [existing database and indexes](flashlight.md#provision-an-issuer), then update Flint and verify readiness on each replica. From Flint v0.5.0 with Flashlight v0.10.0, keep the same Keyspace, data key, history and configuration. This SDK update preserves the wire protocol and stored records. No data migration or reinitialization is required.

### Upgrade to v0.5.0

1. Back up the issuer and keys. If upgrading from before v0.3.0, review the [registry migration](#upgrade-to-v030) first. Deploy the matching server and Web assets together. Start interrupted sign-ins in a fresh tab. Request a new link if enrollment was interrupted after consuming the confirmation link.
2. Check any custom sign-in UI. Send only `{"mode":"login"}` to `POST /api/passkeys/begin`. Supplying `email`, even an empty string, returns HTTP 400. Old email-bound challenges fail at completion. On successful login, `POST /api/passkeys/finish` sets the session cookie and returns `{}`. The Web UI removes the old `flint.loginEmails` key when the sign-in page opens and local storage is accessible.
3. Review the [registration terms](#publish-registration-terms) and [profile defaults](integration.md#profile-claims-after-registration) before opening signup. Existing accounts keep their saved preferences, including empty values. No profile backfill is required. Check the gateway’s [image policy](architecture.md#web-application-and-image) if external picture previews are in use.
4. Verify readiness, direct sign-in and OIDC account selection. Open signup in each display language and check the published text. Existing SMTP settings remain in effect. Review the [relay rules](#change-mail-settings) before changing providers.

### Upgrade to v0.3.0

Back up the issuer, configuration and encryption keys. Drain older replicas before starting the new version. The first startup upgrades the OIDC registry to `registry-v2` and prevents previous OIDC readers from using the upgraded policy. Keep pinned file baselines unchanged and check [retired claims](client-administration.md#retiring-preferred_username). Clients must tolerate an absent `preferred_username`. Restart interrupted authorization flows. Verify readiness before routing traffic. Rolling back the image alone cannot reverse this migration. Follow the restore procedure with a compatible backup and a new history if rollback is necessary.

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

Deliver a grant via an independently authenticated channel to the verified person. Use `/setup#grant=<grant>` for the first administrator or `/verify-email?purpose=admin#grant=<grant>` for independent recovery. For a disposable test issuer use the [local setup helper](../deploy/compose/README.md#enroll-the-local-administrator). Only successful activation closes setup. Earlier outstanding bootstrap grants then fail. Never send an administrator recovery grant by email. The recipient registers a passkey and signs in separately. Public recovery cannot replace an administrator's passkeys.

For authors and moderators, enroll two independent passkeys and turn off mailbox recovery under [personal security](self-service.md). Demoting an administrator leaves recovery locked. Document a support channel and independent checks before enrollment. Decline unverifiable requests. For [shared account deletion](shared-issuer.md#deleting-the-issuer-account), keep a restricted case per request and track export, transfer, disposition and follow-up for each service. Close only after all services have responded.

## Administrator console

1. Sign in with a passkey and open `/admin`. Search for another account using its verified email or the reference shown in the console. The Operator's private ID is separate. Verify identity independently before promoting an ordinary user. The target must sign in again. Keep a second verified administrator available. Neither channel can remove the last active one.
2. Review the selected account, operation and affected access. Every change requires fresh passkey verification. For a suspected compromise, suspend access or revoke all existing authority. Terminating a single Flint session leaves other sessions and issued tokens under their own expiry rules. See [account controls](administration.md#account-and-incident-controls).
3. Review [client ownership](integration.md#change-registrations-and-signing-keys) before creating or editing a client. Deliver a newly generated Basic secret directly to the authorized client through a protected channel. If the response is lost, inspect the registration and audit log before rotating again. Issuer signing keys are read-only in the console.
4. Check the audit log by actor, target and action. A lost response may follow a successful change. Inspect the resulting state before making a new request. An outage may prevent recording a rejected change. Alert on increases in `flint_audit_failure_total` and review deployment health.

The dashboard combines [rolling counts](admin-storage.md#bounded-discovery) from Flashlight with process counters that reset on restart. Continue partial pages, including empty ones. The console reports readiness only after validating a live session against storage. SMTP status starts as unknown and shows the latest persisted observation for this history across Workers, with its timestamp. Login totals count completion attempts with a live login challenge. The private Server metrics endpoint reports local traffic and rate limiting. Use the shared queue, Worker logs and Whistle history to investigate delivery.

### Change the service name and theme

1. Open **Administration → Appearance** at `/admin/appearance`. Enter a [display name](configuration.md#display-name-validation) and choose a theme. Check the sign-in preview in any supported language. **Discard changes** restores the values you loaded.
2. Choose **Verify and save** and verify your passkey. The issuer stores both settings together in Flashlight. All replicas use the saved settings without a restart. If another administrator saved first, reload the page, review the current settings and reapply any changes you still want.
3. Open a fresh sign-in page to check the result. The new name also appears in new passkey registration prompts. Existing passkeys keep working. The issuer URL, RP ID, client names, accounts and pairwise subjects stay the same.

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

Choose **Verify and save** and verify with a passkey. Saving only commits the settings. Test delivery using a mailbox you control and check **Administration → Mail** for retries. **Restore startup settings** removes all overrides, including the saved password, CA bundle and client key pair, after another passkey check.

Each queued message retains its sender, [language](localization.md) and original deadline. Empty sender names follow the service name at enqueue. Older messages without a sender snapshot use startup defaults for the missing values. Review pending deliveries before changing relays. The next attempt uses the current relay and credentials. Check that the relay accepts the original sender.

## Configure Whistle

Use the [v0.3.0 configuration guide](https://github.com/anaregdesign/whistle/blob/v0.3.0/docs/configuration.md) and [disposable example](../scripts/local-whistle.sh). The fixture uses dedicated Hitch v0.18.0 Stores for Whistle and separate v0.17.0 Stores for Flashlight. Do not reuse the issuer Keyspace. Configure one Push subscription on each source. Give each subscription a private redrive topic with a matching group and partition count.

| Source | Subscription | Worker path | Tick |
| --- | --- | --- | --- |
| flint.reconcile | flint.reconcile.worker | /push/reconcile | 5s in Compose |
| flint.mail | flint.mail.worker | /push/mail | none |
| flint.events | flint.events.worker | /push/events | none |
| flint.purge | flint.purge.worker | /push/purge | none |

Use a 20-second Push timeout. Include startup and network overhead in sizing. Keep at least five seconds after claim plus 250 ms for the response. Reconciliation keeps two seconds for checkpointing. A repeated suffix without sufficient time returns a retryable failure. Monitor available and remaining time in Worker logs. Keep the broker available to drive periodic work, even when the receiver scales to zero. At five seconds the nominal idle rate is 17,280 ticks per day per issuer. At thirty seconds it is 2,880. A longer interval adds discovery latency. Both need storage and capacity planning.

Start with one partition and one in-flight attempt per subscription in development. Size partitions, `max_in_flight` and `min_interval` against measured throughput, SMTP quotas and storage contention. Keep the production default transport policy of five attempts per cycle unless capacity or provider constraints require different settings. The disposable events lane uses two attempts with a short delay to exercise DLQ handling.

On rising lag, inspect GetSubscription, GetEvent, delivery history and dead letters. SetPaused stops new reservations. Observe active attempts and issuer leases before fencing the Worker. Never submit a new producer ID to bypass an unresolved publication. For a live job, correct the failure then redrive the original dead letter. Audit and discard obsolete or expired entries. Treat conflicting IDs and expired lookup windows as operator incidents. Retain the sealed row while investigating. Before changing delivery policy, check Whistle's pinned routing manifest.

## Delivery and cleanup

Each reconciliation Push reads up to 100 keys with a fixed exclusive cutoff or resumes an encrypted suffix. A continuation is a hint. A later Tick can recover progress. The Worker rereads and guards each current record. A failed delivery creates a new generation for scheduled publication. Manual retry can advance a submitted retry only before its due time. Recovery of a lost lease waits for transport acknowledgement. See the [delivery contract](worker.md). Notifications are committed with the relevant change. A worker acquires a delivery lease before connecting with the selected, verified SMTP TLS mode. Delivery can repeat if acknowledgment is lost. The link remains single-use. During an outage existing passkeys keep working. Check provider delivery separately, allow a retry and request a fresh link if the old one expires.

Retention settings govern eligibility for removal. They do not guarantee physical removal at the exact deadline. Monitor lag and capacity, including permanent subject, credential and handle reservations. Expired authority is rejected on use. Consent removal after account deletion runs in batches of at most 20 client IDs. Audit events retain opaque actor and target references, action, outcome and time.

Monitor successful and failed login completions, rate limits, SMTP failures and pending mail age. Alert on delayed recovery delivery. Track database capacity including permanent reservations for interrupted flows. Measure the time until each application rejects a revoked test session. Keep credentials, addresses and subjects out of labels. A 60-second read limit requires each RP to enforce the [shared sign-in contract](shared-issuer.md#revocation-deadline).

## Backup and restore

Use [offline checkpoints](platform.md#offline-checkpoint) to compare the fenced source with a restored copy. Reconcile staff roles, external bindings, recovery credentials, retained decisions, deletion cases and grant revocations alongside the existing evidence. Reconcile outstanding deliveries separately when changing history.

1. Before production, establish independent evidence of all security changes and permanent allocations through the recovery point. Back up the encrypted Keyspace and protect its data key separately. Test recovery of that key. A new data key cannot decrypt the existing database or recover its private mailbox indexes.
2. Stop traffic, isolate the restored cluster and fence **all** writers, including workers. Discard old requests, cursors and cached versions. Reconcile post-snapshot changes from independent records, including deletions, field removals, retired identifiers, connection and consent generations, recovery protection, credentials, suspensions, policy and key changes. A bounded audit view or an earlier snapshot cannot establish continuity. Keep the issuer offline if evidence is incomplete.
3. Keep the issuer and data key unchanged. Set `FLINT_PREVIOUS_HISTORY` to the history in the reconciled database and `FLINT_HISTORY` to a fresh, never-used ID. Use the isolated `/flint-init` command to compare any required trusted checkpoint and change the marker. Successful binding invalidates previous ephemeral authority and fences writers using the previous marker in this database. External fencing is still required for any separate database copy.
4. Remove `FLINT_PREVIOUS_HISTORY` and `FLINT_RESTORE_CHECKPOINT_FILE`, keep the new ID on all replicas and restart. If interrupted after reserving the new history, inspect the marker and resume initialization with the new ID and both one-time variables removed. Verify readiness and rejection of old links, codes, sessions and tokens. Verify retained subjects, revocations and deleted data against independent evidence before admitting traffic. For uncertain requests, reconcile the receipt internally. Never replay an ambiguous grant or restore a prior history ID.

## Publish a container image

1. Choose a commit on `main` with successful CI and Specification runs. Choose an unused stable version such as `v0.1.0`. Use three decimal components without leading zeroes. Keep released tags fixed.
2. Push the new tag to GitHub. Substitute the chosen version and reviewed commit below.

   ```sh
   git fetch origin main --tags
   version=v0.1.0
   commit=$(git rev-parse origin/main)
   git tag -a "$version" "$commit" -m "Flint $version"
   for module in core server worker; do git tag "$module/$version" "$commit"; done
   git push --atomic origin "refs/tags/core/$version" "refs/tags/server/$version" "refs/tags/worker/$version"
   git push origin "refs/tags/$version"
   ```

3. Check the [Publish Flint image workflow](../.github/workflows/publish-image.yml). Only a new matching tag triggers publication. The job verifies ancestry on `main`, authenticates with its scoped GitHub token and publishes `ghcr.io/anaregdesign/flint` and `ghcr.io/anaregdesign/flint-worker` with the exact Git tag. There is no floating `latest` tag. An ordinary branch push, pull request or tag deletion cannot publish an image.
4. The workflow checks the tag's index digest and pulls both Linux images by digest to verify their architecture, source, revision and version. Record each index digest from the job summary. For the first publication, check the package visibility in GitHub and verify a public pull with an unauthenticated client.

   ```sh
   docker --config "$(mktemp -d)" pull "ghcr.io/anaregdesign/flint:$version"
   ```

Publishing an image leaves running issuers unchanged. Each installation needs its own [configuration](configuration.md) and secrets.

## Before launch

Confirm the final issuer, RP ID, trusted DNS, TLS, approved sectors, SMTP, service name, administrator verification procedure and client key custody. [Review the registration terms](#publish-registration-terms) for your deployment before inviting users. Set lifetimes, send limits, clock tolerances, retention and recovery objectives. Exercise the [release scenarios](external-specification.md#operations-and-release-acceptance) with the actual gateway, backup mechanism, supported browsers and physical authenticators. Qualify database failover separately. See [implementation coverage](verification.md#implementation-checks) for the local evidence and its limits.
