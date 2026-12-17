# Application connections and consent

This contract extends the [external specification](external-specification.md) for [Issue #52](https://github.com/anaregdesign/flint/issues/52). A connection records a successful OIDC code exchange for one issuer, account and client. The [relying party](shared-issuer.md) decides membership, roles and local sessions separately. Two clients can share a subject without sharing connections or consent.

## Authorization and exchange

- Resolve approved personal claims from the requested scopes. Require current consent for each personal claim for **every client**. Keep `first_party` as registration metadata only. Changing it grants no permission. An initial request for `openid` alone can reuse SSO without a consent screen. Reconnecting after a disconnect always requires explicit confirmation, including for `openid` alone.
- Use one record at the existing per-account, per-client consent key. Store a connection flag, two positive generations (grant and consent), and authorized claim names without their values. An absent record starts disconnected at (1, 1) with no claims. An inactive record with grant generation above 1 requires confirmation. Never decrement, reset or wrap a generation. Reject a change if either required increment would overflow. Retain the inactive record until account deletion.
- When an account has been selected, guard the current connection or its absence. Prompt for approval on `prompt=consent`, reconnection, or missing personal permissions. With `prompt=none`, return `consent_required` when an otherwise valid session would need approval. Missing or stale authentication takes precedence. Freeze both generations on the pending consent. Recheck them on viewing or answering that prompt, together with the original browser, session, account, client version, history and deadline. Reject stale prompts locally and require a fresh request.
- A denial issues no code. An approval binds the affirmative decision and the exact requested permissions to this code only. Bind **all** codes to the two observed generations. Issuing a code, abandoning authorization or failing exchange creates no connection and grants no persistent permissions. Subject assignment retains its independent non-reuse rule.
- At exchange require the live generations to match and either the affirmative decision or sufficient current permissions with no reconnection required. Commit the active connection and union of old and newly approved claims in the same guarded batch as code consumption, spent-code evidence, token and receipt. A committed exchange establishes a connection even if the reply is lost or the token is later revoked. A failed guard changes nothing. Preserve all [other exchange and replay checks](external-specification.md#oidc-web-profile). Carry both generations on the token.
- At UserInfo require an active connection, positive token generations and an exact grant generation even for `sub` alone. For extra claims require the consent generation to match and each name to remain authorized, in addition to the frozen grant, current client approval and live value. A mismatch of consent generation alone omits every extra claim. Check the same connection version through commit. Never use a connection to bypass a revoked token, account security epoch or client revocation epoch.

## Personal controls

| Decision | Guarded change | Effect on earlier authorizations |
| --- | --- | --- |
| Withdraw personal permissions | Require a connected app with personal permissions. Clear all names and advance the consent generation. Keep the connection. | Earlier consent screens and codes fail. Earlier tokens remain eligible for the identifier alone even after new approval. |
| Disconnect | Require a connected app and a fresh, single-use passkey proof for this account and session. Clear all names, mark inactive and advance both generations. | Earlier consent screens, codes and tokens fail permanently. Reconnecting requires explicit approval and a new exchange. The subject stays the same. |

Guard the deployment, authenticated session, account and targeted connection. Commit each decision, any proof consumption, audit event and receipt together. Administrator withdrawal uses the same change with the [administrator checks](administration.md). Neither action affects another client, a Flint session, an already delivered ID token or data the application already holds. Participating services enforce the [revocation deadline](shared-issuer.md#revocation-deadline). A disabled client's connection remains available for withdrawal or disconnection. On account deletion purge both active and inactive records with the existing bounded consent cleanup. Reconcile both generations through restore.

## Browser API

Use the [browser journeys](browser-journeys.md) and the existing same-origin JSON POST controls. Do not cache responses.

- `GET /api/flow?flow=…` requires one valid pending handle and its browser cookie. Check issuer, history, expiry, current enabled registration, version and exact redirect. Return only `client_id` and `client_name` from the registry. This read needs no login, performs no continuation and reveals no account, callback, claims or secret. Return HTTP 400 `invalid_request` for stale, missing or unbound requests and HTTP 503 `temporarily_unavailable` on dependency failure.
- Authenticated `GET /api/consents` returns `{"clients":[{"client_id":"blog","client_name":"Blog","claims":[]}]}` for one identifier-only connection. List all active connections for the signed-in account including disabled clients. Show the saved permission names even if the current client policy is narrower. Use bounded guarded batches. The list is informational and cannot establish membership or authorization.
- `POST /api/withdraw` accepts `client_id`. `POST /api/disconnect` accepts `client_id` and `proof`. Both return HTTP 200 with `{}` only after confirmed success. On failure inspect the current state before a new attempt.

## Upgrade from v0.5.1

Fence previous servers and workers before serving the new contract. Upgrade all replicas, UI and participating applications together. Keep account IDs, subjects, client registrations, sector ownership, key material and existing session limits. Reject legacy pending authorization flows, codes and UserInfo tokens. Have applications discard unchecked local sessions and restart authorization.

A legacy claim array cannot establish that exchange succeeded. Interpret it as inactive at (2, 1) without permissions. Require explicit confirmation on the next authorization. Replace it on successful exchange or remove it during account cleanup. No historical connection is inferred from a subject reservation. The inventory may therefore omit earlier uses. Do not run mixed versions or downgrade in place. A rollback must retain current revocations and use a reader that enforces this contract.
