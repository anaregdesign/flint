# Personal security controls

This contract extends the [account lifecycle](external-specification.md#account-lifecycle) for [Issue #52](https://github.com/anaregdesign/flint/issues/52). It applies to ordinary users and administrators managing their own account. The issuer never infers a device from a session or passkey. A single credential may be available on more than one device.

## Browser API

Require the current active account and a live Flint session on every request. Keep responses private with `Cache-Control: no-store`. Use the exact issuer Origin and `application/json` on every browser POST. Determine the owner from the cookie. A request cannot choose another account.

`GET /api/account` adds `recovery_locked`, the effective Boolean block on email recovery. Each entry in `passkeys` retains its `id` and may include a private `label` and `created_at` in UTC RFC 3339 format. Set the date at enrollment, including initial registration and replacement. Omit an unknown date for a legacy key. Preserve both fields across assertions. Never expose these fields through OIDC, the administrator console, mail, or audit. Remove them together with the credential.

`POST /api/security` takes an `action` string and the fields below. Every change on this endpoint also takes a fresh, one-use `proof` from a verified passkey reauthentication. Check its purpose, current account, revision, history, session and deadline. Consume it in the same guarded transaction as the change, audit event, required notification intent and receipt. Never return success before confirmation. A lost response requires checking current state before another change.

| Action | Additional fields | Effect |
| --- | --- | --- |
| `sessions` | Optional opaque `cursor` | Read one page of live sessions. No proof required. |
| `revoke-session` | `id` from this user's session list | Delete exactly that other live session. Reject the current session, which has its own sign-out action. |
| `revoke-all` | None | Advance the account epoch and revision. Keep all passkeys. |
| `lost-key` | `id` from this user's passkey list | Remove the selected credential and advance the epoch and revision together. Require another enrolled key to remain. |
| `label-key` | Passkey `id` and `label` | Store a personal name or clear it with an empty string. |
| `lock-recovery` | None | Turn off email recovery for an ordinary account with at least two enrolled keys. |
| `unlock-recovery` | None | Restore email recovery for a protected ordinary account. |

Return HTTP 200 with `{}` for a confirmed change. Reject unknown actions, invalid fields and ineligible targets with HTTP 400. Missing authority or a stale proof gives HTTP 401. Return HTTP 409 on a guard conflict and HTTP 503 for unavailable or inconclusive storage. Refuse epoch overflow. Preserve account ID, role, email ownership, profile, pairwise subjects, remaining credentials and permanent reservations.

## Sessions and lost credentials

Return `{"sessions":[{"id":"…","auth_time":"…","last_activity":"…","expires":"…","current":true}],"next":""}` from `sessions`. Use RFC 3339 times, the earlier session deadline and an opaque reference that cannot authenticate. Mark only the requesting session as current. Exclude other owners, expired sessions and obsolete epochs or histories. Never renew another session while listing or revoking it. Exclude IP addresses, User-Agent strings and device fingerprints.

Use [bounded discovery](admin-storage.md#bounded-discovery) with at most 20 candidate sessions per request. Bind the protected continuation to this issuer, history, account, session and view. A page can be empty with a nonempty `next`. Continue with that value as `cursor` until `next` is empty. Revalidate each selected session at the time of revocation. An individual revocation leaves existing codes, tokens and application sessions under their own validity rules.

Offer ordinary removal separately via `POST /api/passkeys/remove` with `id` and `proof`. Require another key and keep existing sessions. Explain that a lost key calls for `lost-key` instead. Both `lost-key` and `revoke-all` invalidate **all** previous Flint sessions, pending codes, UserInfo tokens and recovery grants, including the caller's session. Clear the cookie and require sign-in again. Participating applications enforce the [revocation deadline](shared-issuer.md#revocation-deadline) on their own sessions. Show the remaining access window before the user confirms the operation.

Trim surrounding whitespace and reject a label longer than 64 Unicode code points. Reject invalid UTF-8, replacement characters, control characters, line or paragraph separators and bidirectional controls before trimming. A nonempty label must include [visible characters](configuration.md#display-name-validation). Render labels as text and identify the credential by ID even if two labels are equal.

## Recovery protection

By default, an ordinary account can recover by email. Encourage a second passkey with an independent provider. Before enabling protection, arrange an independent verification procedure and a support contact with the operator. The blog and social network decide which users require this protection before granting publishing or moderation rights. Flint never assigns such roles.

Enabling or disabling protection requires the user's current passkey proof. Reject redundant changes. Advance the account revision on change so earlier recovery links and enrollment grants cannot be used even after a second change. The two-key requirement applies when opting in. Losing a key or recovering with one replacement leaves protection enabled. Administrators and delegated staff always require independent recovery. Reject both policy changes for those accounts. Enabling recovery protection clears [offline codes and provider links](access-options.md) atomically. If a provider was linked, also advance the account epoch to end existing sessions. On demotion retain independent recovery until the user explicitly re-enables email recovery.

Check the policy on public requests, delivery, link verification, enrollment and completion. Return the same generic response for a protected mailbox as for an ineligible address. Issue no mail recovery grant. Separate the following trusted operator actions and require a matching active account at issuance and completion.

| `POST /operator` action | Account | Stored grant purpose |
| --- | --- | --- |
| `recover-admin` | Administrator | `admin` |
| `recover-protected` | Delegated staff or ordinary account with email recovery disabled | `protected` |

The operator must verify the requester independently of the mailbox, check the intended account and retain attribution before making the request with the private `account` ID. If identity cannot be established, refuse recovery. Deliver the one-use grant through an independently authenticated channel using `/verify-email?purpose=admin#grant=<grant>` for either operator action. The page selector carries no role or authorization. Only the server checks the stored purpose, account role, policy, history, revision and deadline. Follow the existing [replacement rules](external-specification.md#recovery-suspension-and-deletion) including a fresh sign-in. No key or policy change grants administrator rights.

## Notifications and upgrade

For passkey addition, the existing reauthentication proof authorizes the enrollment challenge at the start. Consume that challenge at completion after rechecking the session and account version. Enqueue a localized security notification to the current verified address on each additional key (`key-added`), removal including loss or administrator removal (`key-removed`), or self-service recovery policy change (`recovery-locked`, `recovery-unlocked`). Existing recovery uses `replaced`. Never include a grant or credential. Check current account, address, history and delivery deadline when leasing these messages. The address-change notice to the previous address remains a separate exception. Mail delivery may retry independently of the confirmed change.

Stop old writers before upgrading. Legacy ordinary accounts keep email recovery. Existing administrators retain independent verification. No old writer may ignore a protected account's policy or discard key metadata. Preserve the lock, epoch and credential retirements across backup and restore.
