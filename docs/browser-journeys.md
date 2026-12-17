# Shared account browser journeys

This contract extends the [external specification](external-specification.md) for [Issue #52](https://github.com/anaregdesign/flint/issues/52). The issuer authenticates the person. Each relying party (RP) owns membership, public names, roles, content, subscriptions and its own sessions.

## Returning to an application

- On `/login`, `/signup` and `/recovery`, a direct visit has no requesting app. When a `flow` is present, ask the issuer for `GET /api/flow?flow=…`. A live transaction bound to this browser and the current registration returns only `client_id` and `client_name`. Show the registered app name and ID as text, independently of issuer branding. Ignore proposed names and return addresses in the URL. This lookup cannot resume authorization, return a callback or expose an account.
- Keep the handle when navigating among these pages. Reject invalid, expired and unbound requests locally with guidance to start again at the app. On a temporary failure offer a retry. A separate direct sign-in remains possible. After successful authentication, only an issuer-validated continuation can take the browser back to the app. An expired continuation never chooses another app or transfers the transaction to a new browser.
- Show the verified account and requesting app at consent. Distinguish the account identifier from each optional claim. All apps, including those marked `first_party`, need explicit permission for personal claims. Show accept and decline actions even when reconnecting for the identifier alone. Describe approval as permission to sign in and connect. A user joins an app separately. The RP provides account selection with `prompt=select_account` and preserves unfinished work locally when login must restart.

## Signup and recovery

1. Before and after requesting a signup email, offer sign-in and recovery to people who may already have an account from another app. Give the same guidance whether or not the address is registered. Never promise delivery. Explain where to check for a message and how to request another. Mention independent operator verification on the recovery page without revealing the policy for any address.
2. If `POST /api/signup` returns HTTP 503 with `{"error":"signup_paused"}`, explain that new signups are paused and keep sign-in and recovery available. Distinguish throttling from a temporary service failure. Never resend automatically.
3. Remove a link fragment immediately and keep the secret only in memory. Opening a link, viewing terms or switching language must never submit it. Before consuming a signup or recovery link, check secure context and the browser WebAuthn interfaces needed for enrollment. If unavailable, leave the link unspent and tell the user to reopen the original message in a supported browser outside the mail app. Email address changes require no new passkey. A capability check cannot guarantee the presence of a usable authenticator.
4. Keep at most the pending purpose and flow handle in tab-scoped storage. Enrollment must work if storage is blocked. Never include the app transaction in an email or copy a grant to another device. A user completing enrollment elsewhere returns to the original tab to sign in, or starts again at the app.
5. Confirm successful creation or replacement of the passkey independently of the application transaction. If that request expired, preserve the completion result and explain how to restart sign-in at the app. Never ask for another signup or recovery solely because the app request expired.

## Connections and account closure

At `/account/apps` display the server's `GET /api/consents` list, including identifier-only connections. A successful code exchange establishes the connection and its new permissions. Approval alone does not add a connection. Show the registered name, client ID and permitted personal fields, with a distinct empty state for an app without personal permissions. Explain that the list cannot establish membership or enumerate all historical access. Keep these decisions separate.

| User intent | Action and visible outcome |
| --- | --- |
| Stop sharing personal details | Offer `POST /api/withdraw` with `client_id` for an app with personal permissions. Refresh the list. An existing connection stays visible with its identifier only. Data already received remains under the app's control. |
| Disconnect one app | Confirm the exact app and explain the loss of access, how to reconnect explicitly and how to contact the app about other sign-in options. Submit `POST /api/disconnect` with `client_id` and a fresh `proof`. Refresh the list on success. Other apps remain connected. |
| Leave one app | Direct the person to that app for membership, posts and data handling. Withdrawal, disconnect and sign-out never request deletion of membership or content. |
| Delete the shared ID | At `/account`, link to the app list and explain the permanent effect across apps. Include disconnected apps and use before the upgrade in the review. Export data and transfer ownership of articles and other assets at each app first. Request verified deletion from the operator. Creating another ID with the same address grants no prior rights. |

Before administrator deletion, remind the operator to complete the [protected per-app review](shared-issuer.md#deleting-the-issuer-account) and track unresolved work. Keep case details outside the browser and issuer audit records. A successful issuer deletion alone cannot establish completion of the app cases.

## Sessions, passkeys and recovery policy

- At `/account/sessions`, request the user's current sessions with `POST /api/security`, action `sessions`. Pass an opaque `cursor` only in the request body. Show sign-in time, last activity, expiration and a current-session indicator. When `next` is present, allow continuation even on an empty page. Never infer that an incomplete page lists every session.
- Use ordinary sign-out for the current session. Confirm `revoke-session` for a selected other session or `revoke-all` for every session, including this one. Explain the scope of each operation and that apps enforce their own session deadlines. After confirmed global revocation, return to sign-in.
- At `/account/passkeys`, show the registration date when known, a short reference and any user label. Support setting or clearing a private label with `label-key`. Encourage another passkey with an independent provider. Passkeys can sync across devices. Never infer which device was lost or which session used a key.
- Keep ordinary removal distinct from `lost-key`. Describe normal removal as retiring that credential while existing sessions remain. Explain that reporting a lost key also revokes all existing issuer sessions and prior authorization. Require another enrolled key for either operation. After confirmed loss handling, return to sign-in. Tell users about security mail for key changes.
- Explain the operator-assisted recovery option to authors and others with elevated app permissions. Ordinary users can choose `lock-recovery` with at least two enrolled keys or restore mailbox recovery with `unlock-recovery`. Explain the need for independent operator verification if all keys are lost while locked. Administrators always require that verification. Never present them with a mailbox recovery toggle.

Every change through [`/api/security`](self-service.md#browser-api) requires a fresh single-use passkey proof. Ordinary sign-out and withdrawal of personal permissions retain their existing session requirements. Identify the target and consequence before committing a destructive change. Explain that a participating app may allow reads for up to [60 seconds](shared-issuer.md#revocation-deadline) after disconnection, global revocation or lost-key handling. Other apps have their own deadlines. Never replay a mutation automatically or report success after an uncertain response. The issuer independently verifies session, account, target and any required proof.

## Browser acceptance

Use the [four interface languages](localization.md) throughout, including help, confirmation, status and error text. Preserve in-progress actions when switching languages. Provide keyboard-operable controls, explicit labels, announced results and reflow at 320 CSS pixels. Keep the issuer's no-referrer policy. Do not record address suggestions, login history, device fingerprints, IP or User-Agent histories, access secrets or private labels in browser storage or logs.

Exercise the above actions in browser tests, including an unbound flow, failed capability check before consumption, throttling, signup pause, identifier-only connection, withdrawal, reconnection, a partial session list, protected recovery and loss of a key. Separately qualify the actual RP integrations on desktop and mobile devices, across browsers and through the selected mail service. A narrow desktop viewport or virtual authenticator alone cannot qualify a physical device.
