# Operating Flint

Use the [disposable Compose deployment](../deploy/compose/README.md) for development. The [Kubernetes example](../deploy/kubernetes/README.md) illustrates two replicas. Neither supplies a production database, backup service, gateway or trusted administrator identity.

## Start and monitor

1. Provision a [dedicated Flashlight database](flashlight.md#provision-an-issuer). Mount protected credentials read-only. Use [role-specific runtime settings](configuration.md#process-settings). Keep clocks synchronized and stop dispatch on clock anomalies. [Configure Whistle](#configure-whistle). Run the Server image once with entry point `/flint-init` before enabling any writer. Require exit status zero.
2. Start `/flint` and `/flint-worker` as independent services, each without arguments. The Worker exposes `/livez` and `/readyz`. For the Server, check `GET /healthz` for process liveness and `GET /readyz` for access to the current database history and OIDC policy. Success is HTTP 204. An old replica can remain live after losing readiness. Drain it. A readiness probe does not test SMTP delivery.
3. Restrict `/operator` and `/metrics` to a private management network. Keep the original HTTPS host. Use `Authorization: Bearer <operator-token>` for account administration and a separate `Authorization: Bearer <metrics-token>` for `GET /metrics`. Both reject browser Origin headers. Give the collector only the metrics credential. The HTTP counter includes probes.
4. Disable logging of query strings, fragments, authorization headers, cookies, payloads and credentials at all intermediaries. Protect backups and give operators individual identities and access logs outside Flint. Coordinate policy changes and [signing key rotations](integration.md) with a readiness check on each replica. Drain before SIGTERM. Allow at least 30 seconds for shutdown.

## Deploy the public identity contract

The v0.9.0 cutover from v0.8.0 changes both subject identifiers and delivery ownership. Plan a replacement deployment. Select Server and Worker images from the same reviewed commit. Before switching traffic, test a transient delivery failure, verify that Whistle retries the original publication and confirm that a replay cannot reuse a live claim.

1. For a replacement, resolve outstanding deletion obligations and reconcile any uncertain deliveries before cutover. Pause the old Whistle subscriptions, drain running attempts and fence all old writers and publishers. Keep the previous deployment and backups isolated. Provision a fresh database, issuer URL, history and keys. Use a fresh dedicated Whistle Keyspace for the new routing manifest and topics. The [v2 outbox](worker.md#job-and-outbox) rejects previous deployment formats and v1 Push messages. No in-place conversion or mixed rollout is supported. Never associate replacement accounts by email.
2. Review registration terms in all supported languages. Explain that all connected clients can match users by public ID. Have applications register again, discard stale sessions and verify the new issuer and audience. Use independently authenticated account linking when needed.
3. Configure the current [client file](integration.md#operator-managed-clients), [Whistle routes](#configure-whistle) and deployment settings. Run `/flint-init` offline. Only publish traffic after both readiness checks pass. Check Discovery for the single public subject type. Test self-service registration, explicit first approval, secret rotation and application revocation from separate replicas. Review issuer limits before opening registration.
4. For subsequent file revision changes within the same format, stop writers and drain in-flight deliveries before reinitializing. The initializer checks the roster, reconciles client and signing policy and validates jobs. A [restore](#backup-and-restore) with a fresh history discards old notifications and preserves deletion work. An interrupted initialization can resume under the same target while fenced. Do not downgrade or run mixed versions.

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

The dashboard combines [rolling counts](admin-storage.md#bounded-discovery) from Flashlight with process counters that reset on restart. Continue partial pages, including empty ones. The console reports readiness only after validating a live session against storage. Login totals count completion attempts with a live login challenge. The private Server metrics endpoint reports local traffic and rate limiting. For mail, the dashboard counts outstanding eligible messages. Check [Pending mail](admin-storage.md#mail-inspection) for publication evidence and **System** for the latest persisted SMTP observation and timestamp across Workers in this history. SMTP status starts as unknown.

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

Choose **Verify and save** and verify with a passkey. Saving only commits the settings. Test delivery using a mailbox you control. If a message is delayed, check **Administration → Pending mail** and follow the [delivery checks](#delivery-and-cleanup). **Restore startup settings** removes all overrides, including the saved password, CA bundle and client key pair, after another passkey check.

Each queued message retains its sender, [language](localization.md) and original deadline. Empty sender names follow the service name at enqueue. Review pending deliveries before changing relays. Each new claim uses the current relay and credentials. Check that the relay accepts the original sender. An in-flight delivery may still use the previous settings.

## Move an existing issuer to Carabiner

Flint v0.10.0 preserves the v0.9.0 data and job format.
The separate v0.8.0 replacement procedure applies only to older issuers.
Fence writers, drain in-flight attempts and preserve both source Keyspaces,
backups, issuer history, encryption keys, subscriptions and pending jobs.
Confirm that the target products support the existing manifests and
storage versions. If they do not, keep the old deployment and follow the
products' supported data transfer procedures before cutover. Never run
initialization against a populated Keyspace or reset the queue.

Set `FLINT_FLASHLIGHT_DATABASE` to the exact existing name, including
`flint` for a deployment that used the former default. For an existing
non-scoped name use `CARABINER_KEYSPACE_MODE=existing` on the host.
Preserve the database and Whistle Topic mappings. Remove both product
URL and CA settings and configure `FLINT_CARABINER_URL` and
`FLINT_CARABINER_CA_FILE` on every role. Issue two distinct mTLS
identities. Replace the Worker’s Publish tokens with its publisher
certificate and key. Preserve the individual incoming Push credentials.

Before resuming traffic, verify both index probes, an existing account,
a committed outbox record and lookup of its original publication.
Restart a Carabiner replica and confirm the same state through its peer.
Keep the previous endpoints, image pins and credentials available for
a fenced rollback. Never serve from two independent copies of the data.

## Configure Whistle

Use the [Whistle configuration guide](https://github.com/anaregdesign/whistle/blob/server/v0.10.0/docs/configuration.md) and [disposable example](../scripts/local-whistle.sh). Whistle and Flashlight use dedicated Keyspaces on the same three-Store Hitch cluster in the fixture. Do not reuse the issuer Keyspace. Configure one Push subscription on each source. Give each subscription a private redrive topic with a matching group and partition count.

| Source | Subscription | Worker path | Purpose |
| --- | --- | --- | --- |
| `flint.reconcile` | `flint.reconcile.worker` | `/push/reconcile` | Tick and continuation hints |
| `flint.mail.auth` | `flint.mail.auth.worker` | `/push/mail.auth` | Signup, recovery and address verification links |
| `flint.mail.notification` | `flint.mail.notification.worker` | `/push/mail.notification` | Other mail, including sign-in alerts |
| `flint.events` | `flint.events.worker` | `/push/events` | RP events and back-channel logout |
| `flint.purge` | `flint.purge.worker` | `/push/purge` | Consent and terms deletion work |

Provision distinct [route credentials](configuration.md#process-settings). Reserve the mTLS publisher identity and producer IDs for this issuer's Workers. LookupPublish confirms admission by topic and producer ID. Its response cannot establish that the original payload bytes match. Keep other publishers out of this namespace. Restrict Push access to Whistle and prevent direct access around a trusted ingress. Disable automatic retries and request replay in gateways and proxies. Keep separate Whistle operator credentials outside Flint, including the Worker and browser. Give operators only the permissions needed for their subscriptions. Never grant Discard for purge work.

Set `tick_interval` only on `flint.reconcile`. Keep Whistle available when the Worker scales to zero. The Compose interval of five seconds yields a nominal 17,280 ticks per day per issuer. Thirty seconds yields 2,880 at the cost of longer discovery latency.

Use a 20-second Push timeout. Include startup and network overhead in sizing. The Worker respects earlier deadlines and reserves 250 ms for the response. Reconciliation reserves two seconds for checkpointing. SMTP and RP delivery need at least five seconds remaining to acquire a claim and **more than five seconds** to start I/O, including four seconds for completion and receipt reconciliation. Check available and remaining time in Worker logs.

Review the [per-route settings table](../deploy/kubernetes/README.md#prepare-the-issuer). Authentication links have separate partitions and retry limits so a delayed notification cannot block their partition head. Size partitions, `max_in_flight`, attempts per cycle and backoff against measured throughput, relay quotas and storage contention. The [Compose smoke test](../scripts/compose-smoke.sh) alone shortens the events policy to two attempts with a 250 ms delay to exercise dead letters and Redrive. Check Whistle's pinned routing manifest before changing policy.

## Delivery and cleanup

Flint commits the job with its business change in Flashlight. The Worker discovers up to 100 keys per reconciliation Push with a fixed exclusive cutoff or resumes a saved suffix. A later Tick can recover progress if a continuation is lost. Whistle owns scheduling, attempt limits, delivery history, dead letters and Redrive. See the [delivery contract](worker.md#job-and-outbox).

1. **Check publication.** For mail, inspect the topic, purpose, deadline and publication state under **Pending mail**. A pending request may already have reached Whistle. The Worker uses LookupPublish after an ambiguous response. It may submit the same bytes again only on confirmed absence within the original seven-day window with room for the full RPC. Investigate lookup-only or quarantined work and preserve the sealed row. Never assign a new producer ID to bypass uncertainty or a conflict.
2. **Trace the original publication.** Acceptance confirms publication only. Give the topic and confirmed Publication ID to a Whistle operator. Check GetSubscription, GetEvent, delivery history and dead letters for lag or failure. SetPaused stops new reservations. Drain active attempts before fencing the Worker. After acceptance Flint never republishes the same step, even if a claim expires.
3. **Check the destination.** A temporary or ambiguous failure returns a non-2xx outcome for Whistle to handle. A definitive SMTP recipient rejection (5xx at RCPT) ends delivery once removal and a failed SMTP observation commit together. A newer observation takes precedence. The system-wide observation cannot identify an individual message. Verify receipt separately. SMTP can accept mail before Flint records completion. A crash or eight consecutive write conflicts on the shared SMTP observation can leave the job unresolved. A later delivery attempt can duplicate mail. Check the relay before any manual resend. Links remain single-use. Request a fresh link if one expires.
4. **Resolve dead letters.** Correct the cause and use Whistle Redrive on the original dead letter for eligible work. The Worker checks current authority, destination and original deadline on delivery. Redrive cannot revive a revoked or expired link. Audit and discard expired notifications with separate authorization. Monitor outstanding deletion work until completion. Purges have no expiry. Investigate and redrive them even after other deliveries have expired. Never discard a purge.

Retention settings govern eligibility for removal. They do not guarantee physical removal at the exact deadline. Monitor lag and capacity, including permanent subject, credential and handle reservations. Expired authority is rejected on use. Consent removal after account deletion runs in batches of at most 20 client IDs. Audit events retain opaque actor and target references, action, outcome and time.

Monitor login completions, rate limits, SMTP health, Whistle backlog, retries and dead letters by subscription. Alert on delayed recovery delivery. Track database capacity including permanent reservations for interrupted flows. Measure the time until each application rejects a revoked test session. Keep credentials, addresses and subjects out of labels. A 60-second read limit requires each RP to enforce the [shared sign-in contract](shared-issuer.md#revocation-deadline).

## Backup and restore

Use [offline checkpoints](platform.md#offline-checkpoint) to compare the fenced source with a restored copy of the same format. Reconcile staff roles, external bindings, recovery credentials, retained decisions, deletion cases and grant revocations alongside the existing evidence. Pause Whistle reservations and drain in-flight attempts. A history change drops old notifications and preserves outstanding deletion progress under fresh publication identities. Reconcile each pending purge with independent evidence before reopening traffic.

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

Confirm the final issuer, RP ID, trusted DNS, TLS, approved client owners and callbacks, SMTP, service name, administrator verification procedure and client key custody. [Review the registration terms](#publish-registration-terms) for your deployment before inviting users. Set lifetimes, send limits, clock tolerances, retention and recovery objectives. Exercise the [release scenarios](external-specification.md#operations-and-release-acceptance) with the actual gateway, backup mechanism, supported browsers and physical authenticators. Qualify database failover separately. See [implementation coverage](verification.md#implementation-checks) for the local evidence and its limits.
