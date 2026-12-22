# Shared services and operations

This section of the [external specification](external-specification.md) applies to [Issue #56](https://github.com/anaregdesign/flint/issues/56). See [SDK integration](clients.md), [account controls](account-center.md), [alternative sign-in](access-options.md) and [OAuth](oauth.md).

## Lifecycle delivery

Use a separate registration per service. Configure an HTTPS `events_uri` for lifecycle changes and optionally a `backchannel_logout_uri` for [logout](oauth.md#logout). Restrict egress to trusted services and verify host ownership. The sender checks public addresses at dial time and refuses redirects. The first successful code exchange with these settings binds the service to its public subject and destination digests. Another exchange refreshes the subscription. Disconnect removes it. No earlier activity is replayed on subscription.

- Snapshot eligible recipients in the command and bind the exact command to the guarded change. Account deletion also removes the subscription record. Subject-wide logout accompanies `account.suspended`, `account.deleted`, `account.recovered`, `session.revoked` and `connection.disconnected` when configured. Revocation includes lost-key response, administrator key removal, role changes and revocation of all sessions. Routine local sign-out and individual session removal have no subject-wide effect.
- Other events include `account.deletion_requested`, `account.reinstated`, `account.email_changed` and `consent.withdrawn`. Send connection and consent changes only to that service. A deletion request opens a review. Never delete service content solely on receipt of that request.
- The [Push Worker](worker.md) tracks event and logout obligations separately within one command. Claim each call under the current enabled registration and matching destination. Send only after Apply. A recipient 2xx confirms its own effect. Use Continue after durable partial progress. Failed or ineligible destinations remain unresolved for retries or DLQ review. A crash or lost reply may produce duplicates. Keep [online revalidation](shared-issuer.md#revocation-deadline) and reconcile [deletion cases](account-center.md) independently.
- For lifecycle events, accept an HTTPS POST of type `application/secevent+jwt`. Verify the RS256 signature against the pinned issuer JWKS, type `secevent+jwt`, exact `iss`, client `aud`, known public `sub`, recent `iat`, original occurrence time `toe` and unique `jti`. The `events` object has one key formed from the issuer, `/events/` and the event name, with an empty JSON object for its value. No profile data or application roles are included. Deduplicate by issuer and event ID across retries. Persist the receipt and work before acknowledging. Never treat a notification as a login credential.

## Delegation and automation

Full administrators can use `set-staff` on another active ordinary account with a fresh passkey proof. Submit the target's account reference and an `id` of `support`, `audit`, `clients` or `none`. Check the current protected account, session and role on every delegated operation. Role assignment and removal revoke earlier epochs, clear recovery codes and external bindings, and leave email recovery locked. Staff cannot change recovery protection. Only full administrators count toward the administrator minimum.

| Role | Access |
| --- | --- |
| `support` | Read account directory, user detail, sessions and consents |
| `audit` | Read retained audit entries |
| `clients` | Read registrations and perform client changes with a fresh passkey proof |

Keep `/operator/clients` on a private management network. Mount a dedicated, independent `FLINT_MANAGEMENT_TOKEN_FILE` only if automation is needed. Send its encoded value as a bearer credential without an Origin header. GET returns the client inventory. POST accepts the [client command](client-administration.md) as JSON, omitting the browser proof. Apply the same client ownership, validation, version, secret disclosure and audit rules. The private credential grants only client management. Record the initiating operator externally and keep one-time secrets out of logs.

## Monitoring and email

The private metrics endpoint exposes per-process counts and latency sums tagged by registered `client_id` and `stage` for authorize, token, userinfo, introspect and revoke. Use `flint_protocol_requests_total`, `flint_protocol_errors_total`, `flint_protocol_seconds_sum` and `flint_protocol_seconds_count`. Series are capped at 1024 client-stage pairs per process. Observe delivery with `flint_event_success_total` and `flint_event_failure_total`. Alert on an increase in `flint_login_failure_bursts_total` and review traffic. The counter increments once at the tenth failed passkey login in a one-minute window starting at a failure. It never locks users out. Aggregate across replicas in the collector.

Set `FLINT_LOGIN_ALERTS=true` to enqueue a localized email when creating a login session. Verify SMTP capacity before enabling. Existing security notifications are independent. A committed mail intent may be retried or expire.

## Uploaded pictures

An authenticated user can POST a base64 `image` or `{"remove":true}` to `/api/avatar`. Accept PNG and JPEG up to 160 KiB and 2048 pixels per side. Center-crop and re-encode as a PNG up to 160 pixels square, discard the source and metadata and commit the change and audit together. The owner can read it at `GET /api/avatar`. Delete it with the account.

A separate explicit picture URL takes precedence. Never fetch it from the issuer. With live picture permission and no explicit URL, UserInfo returns the exact issuer URL ending in `/avatar` for a stored image. Only this exact URL accepts the same UserInfo bearer token for the private image. Verify the current grant, connection, picture permission and stored image again on each fetch. Never send that token to a third-party host or through a redirect.

## Offline checkpoint

Include Flashlight TTL reclamation in the write fence. Stopping both Flint services leaves TTL collection active. Use an isolated copy served through a Document endpoint with collection paused, or establish an interval in which no stored version is due through the end of the comparison. For an isolated Direct reader keep `CollectTTL` disabled and fence all other access to that copy. Never drop expired records from the comparison or accept a mismatch by repeating it.

With traffic stopped and every writer and worker fenced, run `/flint-checkpoint` without arguments using the same mounted configuration and secrets. Save its single line to a protected file outside the backup. Run the command against the isolated restored copy and compare before making any changes. The HMAC covers the ordered logical keys, decoded payload bytes and logical expiry times, including deployment state. Namespace-local version stamps are excluded. A missing marker, invalid record or failed page prevents success.

Follow [backup and restore](operations.md#backup-and-restore) including independent reconciliation of every change after the cut. If the reconciled records differ from the backup, establish a separate trusted checkpoint of that reconciled source before copying it to the restore target. To enforce a comparison in the isolated /flint-init process, set `FLINT_RESTORE_CHECKPOINT_FILE` to the matching trusted file with `FLINT_PREVIOUS_HISTORY` and a new history. A mismatch blocks binding. Remove both one-time variables after success. A matching digest establishes equality with that snapshot only. It cannot prove the completeness of the backup or recover later changes.
