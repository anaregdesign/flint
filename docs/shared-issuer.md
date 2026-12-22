# Shared sign-in across independent services

This is part of the [external specification](external-specification.md) for [Issue #52](https://github.com/anaregdesign/flint/issues/52). It defines the responsibilities of Flint, participating server-side relying parties (RPs) and the operator. An RP that keeps its own unchecked session cannot offer the termination guarantee below.

## Identity and participation

Each service has its own client registration and keys. All clients see the same issuer-wide subject after approval. SSO authenticates the account independently of its per-app permissions. Index local memberships by service and exact validated `(iss, sub)`. A profile value, connection, email ownership or successful OIDC exchange alone never grants membership.

1. Public reading requires no account. After login, show the local account and proposed public name. Offer account selection via `prompt=select_account`. Keep draft content on the application side when restarting authentication.
2. Join only on an explicit, authenticated decision in that service. Check any local invitation and terms and record the accepted edition and time if the service requires it. A cancellation, interrupted registration, SSO, or repeat visit leaves local membership and permissions unchanged. Initial profile suggestions require user confirmation. Existing bylines, handles and moderator roles stay local.
3. Permit publishing only for a current member authorized by the application. Leaving ends that service's sessions and membership. Rejoining requires an explicit new decision. A local restriction survives authentication and cannot be cleared by leaving and rejoining. Local removal and moderation do not suspend the shared account or another membership. Enforce these checks atomically with the protected application action.
4. Configure independent logins and recovery protection for privileged accounts. Verify fresh authentication with `max_age=0`, the same principal and a new transaction for changes such as transferring publication rights. Never infer application privilege from Flint administrator status.

## Revocation deadline

Participating RPs keep UserInfo tokens on the server. Use `openid` alone where possible. A validated ID token initiates a login. A successful live UserInfo check for that token's exact subject is required before admitting the session and whenever the last check is stale.

- Store the validated issuer, subject, token, conservative token deadline and freshness deadline together. Pin the issuer and published UserInfo endpoint. Send the bearer token only over trusted HTTPS and never follow redirects. Use fresh PKCE, state and nonce and [validate the token response](integration.md#sign-in-and-retrieve-claims).
- A positive observation lasts **less than 60 seconds from the start of its request**, capped by the access token deadline and any shorter local session deadline. Never measure from receipt of a delayed response. Use a trustworthy elapsed time source, reject backward time and expire the observation on process restart. After an outage or restart check again before serving. Require a fresh check for writes, including join, leave and publish. A request already authorized may complete after a subsequent revocation.
- Deny access on absent evidence, expiry, unexpected issuer, mismatched or missing subject, refusal, malformed reply, timeout or unavailability when checking. Never extend a failed check using a cached earlier success. Renew through an authorized refresh flow where enabled, or go through OIDC again after expiry. Recheck local membership independently. Do not cache personal claims as authority. Leave public reading available during outages.
- Suspension, account deletion, successful recovery, lost-key response and revoking all sessions invalidate all old UserInfo grants. Disconnect invalidates that account's grants for one client. A client-wide revocation invalidates all its grants. A withdrawn claim ceases to be disclosed to that client and does not terminate a subject-only session. A single Flint session logout or individual session revocation ends that Flint session only. An application logout ends its own session. A separately confirmed RP-initiated `/end_session` revokes grants from the current issuer session. Do not silently sign the user back in on a logout landing page.

The revalidation deadline holds independently of optional event delivery. A notification can accelerate local cleanup. It gives no protection for an application that validates an ID token once and continues to authorize indefinitely. The [reference RP code](../core/examples/relyingparty) and integration tests illustrate the application side.

Use the [server-side SDKs](clients.md) for sign-in and revalidation. Optional [signed lifecycle and logout events](platform.md#lifecycle-delivery) can shorten the delay. The same online checks still apply when the recipient is unavailable.

## Deleting the issuer account

Handle each verified deletion request with the [account center](account-center.md#shared-id-deletion) and the operator’s restricted support channel. A passkey-verified request opens a case with an opaque reference. Only the separately authorized delete operation closes the account. Confirm identity via a trusted channel. Show the requester their connections, identify previous and disconnected services with them, and explain that local records can outlive authorization. The connections page cannot establish completeness, especially after upgrading.

- Before irreversible deletion, arrange export, transfer sole ownership or moderation responsibilities, and record the requested disposition of articles, comments and posts with each service. Verify the corresponding membership in that service. Never match by email alone. Keep the last active Flint administrator protected.
- Record the state and update time for each service in Flint. Keep the corresponding local case reference, owner and completion evidence in the support channel. Include previous or disconnected services and reopen a review after a new exchange. Keep the cross-service case outside the account tombstone. Limit access and retention. Do not collect bearer tokens or private credentials.
- On confirmed deletion, authorization ends under the rules above even if a service is offline. Retry the local follow-up on return. Close the case only after confirming every disposition and notifying the requester via the agreed channel. Deleting one service membership never initiates this procedure.
- A new signup with the same address receives a new subject. No prior privileges, permissions, private posts or article ownership follow it. Reapply deletions and revoked authority during restore.

## Admission and observability

Read all settings at startup. Every replica of an issuer uses the same values. Reject missing or invalid settings. No application arguments are accepted.

- `FLINT_SIGNUP_PAUSED` is exactly `true` or `false`. When true, decline new public signup link requests with HTTP 503 `signup_paused` independently of account existence. Existing links and grants keep their normal deadlines. Recovery, existing login, email changes and administrator provisioning remain available.
- Keep per-route direct peer limits. A trusted edge applies per-client request limits before proxying. Never infer client addresses from arbitrary forwarding headers. Do not share the signup route's budget with login, verification or recovery. Size peer limits for the actual gateway and NAT topology.
- For each valid link request, include the same budget policy even for an ineligible address. Charge at the guarded Worker decision. Reserve `FLINT_RECOVERY_RESERVE` attempts from `FLINT_SEND_LIMIT` exclusively for mailbox recovery. Signup and email change share the remainder. Each pool has its own fixed `FLINT_RATE_WINDOW` starting on its first accepted attempt. There is no borrowing. Require 1 ≤ reserve < limit ≤ 1,000,000. This bounds admissions in the respective windows, not the total number of SMTP retries or sends across a window boundary.
- Within each pool use a private address key. Enforce both `FLINT_RATE_LIMIT` per address per fixed window and a positive `FLINT_SEND_COOLDOWN` between attempts. The cooldown is independent of the window boundary. At equality the next attempt is eligible, subject to the other limits. Denial updates neither address nor pool. Admit both counters and the cooldown atomically, with deployment guards and a receipt. Retry only a definite conflict. A committed charge survives delivery failure. An ineligible address can consume a charge without issuing a link. Bind the link and operation result to the same command. Security notifications use neither pool.
- Use HTTP 429 for synchronous throttling. Public link admission returns 202 before the Worker budget decision. Enforce independent edge limits before Publish. Do not disclose registration state. Monitor SMTP retry backlog and capacity independently. Login with an existing passkey never requires live SMTP.
- Require a separate `FLINT_METRICS_TOKEN_FILE` secret under the same encoding rules as the operator token. Reject reuse of the operator or data key. Only this credential can read private `GET /metrics`. It conveys no operator authority. Both routes reject browser Origin headers. Keep request labels free of user, issuer secret, address and subject data.

## Deployment boundary

Start a replacement with a fresh Namespace, issuer URL, history and key material. Keep old systems isolated. Never import previous client credentials, reservations or user identifiers into this deployment, reuse an issuer for a reset, or merge accounts by email. Reject a deployment marker from any earlier format during initialization, serving and restore. Restore only the current format with independently reconciled security evidence and a new unused history. Fence all prior writers and in-flight deliveries.

## Qualification boundary

Exercise the [release scenarios](external-specification.md#operations-and-release-acceptance) with two independently registered services. Include first visit, cancellation, separate public names, withdrawal, disconnected and reconnected sessions, stale replies, local restrictions, account recovery, one offline RP during deletion, client revocation and non-reassignment. At launch use real device credentials and the chosen gateway, delivery provider and fenced Namespace restore. A passing software release cannot certify these deployment properties.
