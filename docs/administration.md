# Administration contract

This is the issuer-local administration extension for [Issue #23](https://github.com/anaregdesign/flint/issues/23). It applies together with the [external specification](external-specification.md), [storage and monitoring](admin-storage.md), [client administration](client-administration.md) and [localization](localization.md). The initial scope is P0 and P1. Business application roles, impersonation, analytics, arbitrary profile changes and manual subject reassignment are outside Flint.

## Authority

| Principal | Granted operations | Evidence |
| --- | --- | --- |
| User | Own profile, passkeys, address, consent and sign-out | Current authenticated account, with fresh verification for protected edits |
| Administrator | Manage other accounts, approved clients and sector membership within pinned owner boundaries. Inspect operational data and audit. | Current active administrator with a valid Flint session. Every change also requires a fresh one-use reauthentication proof. |
| Operator | Provision the first administrator, verify administrator recovery independently, inspect audit, take emergency account actions, maintain deployment credentials and rotate issuer keys | Trusted provisioning client or deployment access, independent of browser identity |

Keep the existing non-browser `/operator` channel private. Reject an Origin header there. Never send its credential or a signing private key to a browser. The operator handles identity checks and retains individual attribution for shared infrastructure actions externally. Browser administration uses the ordinary same-origin HTTPS and host-only secure HttpOnly session cookie. Each request rechecks the session ID, history, idle and absolute expiry, actor ID, active status, epoch and administrator flag. No client claim, profile value, header, cached admin flag or UI route grants these rights.

Protect every browser POST with the exact issuer Origin and JSON media type. Fail closed on a missing or conflicting dependency. Changes require a verified WebAuthn assertion for the actor that produced a live `reauth` proof bound to this session, account version and history. Consume it in the same guarded batch as the change and its audit event. A failed precondition cannot partially consume it. A retry after an uncertain response requires fresh evidence and inspection of the resulting state. Never return secret material on an unconfirmed commit.

## Initial enrollment and administrator continuity

1. The Operator independently verifies an unused address and entitlement. While setup is open, `POST /operator` with `action=bootstrap` issues an expiring grant for that pending administrator. Deliver `/setup#grant=<grant>` through a separate authenticated channel. The original `/verify-email?purpose=bootstrap#grant=<grant>` form remains supported. The fragment is removed on entry. A GET cannot consume a grant. A normal signup can never confer administrator rights.
2. Recheck setup on enrollment. A valid administrator grant and first verified passkey must activate the account, reserve its address and credential, consume the grant, close setup permanently and establish exactly one active administrator in one transaction. An expired, abandoned or rejected attempt does not close setup. Multiple pending grants are possible. Exactly one activation can win, including across replicas. After closure even an earlier grant cannot activate another administrator.
3. A durable guarded record tracks whether setup has closed and the number of active administrators. Every change affecting this count guards the same version. Increment for promotion or reactivation of a suspended administrator. Decrement for demotion, suspension or deletion of an active administrator. Deleting a suspended administrator does not decrement again. Never underflow, overflow or remove the last active administrator. Apply the same invariant to the Operator. Check the target's current version even if the count is unchanged.
4. On first upgrade, stop old writers, reconcile the existing roster and initialize the guard before accepting requests. Any existing administrator, including a suspended one, closes setup. If all are suspended, the Operator must reinstate one. For a legacy database without a surviving administrator, reconcile any prior provisioning and retirements externally before enabling setup. Preserve the guard through restore. Never clear it to recover access.
5. Only another active administrator can promote an active ordinary account or demote an active administrator. Verify the intended person independently before elevation. Invalidate old sessions, codes, UserInfo tokens and recovery evidence on both transitions. The target signs in again. Ordinary account events preserve role. For administrator recovery, require the separate Operator procedure and a non-mail grant as before.

## Account and incident controls

Use exact normalized email or opaque ID lookup. Keep addresses out of request URLs. List active and suspended accounts with status and administrator filters. Expose only ID, verified email, role, status, credential references, current session timing, pending recovery window and granted claim names per client. Never expose user handles for login, credential public keys, raw cookies, tokens, profile contents, subjects or private mail contents. Display only opaque references for revocable records. Check that every nested target belongs to the account under review.

| Action | Guarded effect |
| --- | --- |
| Suspend, reinstate, delete | Follow the account lifecycle and roster rules. Suspension advances the account epoch. Reinstatement leaves old authority invalid. Deletion is terminal. Preserve permanent reservations. |
| Revoke a session | Delete exactly the selected live session for this target in this history. Other sessions and issued tokens keep their own validity rules. |
| Revoke all | Advance the account epoch and revision. Every previous Flint session, pending code, UserInfo token and recovery authorization loses authority. Existing application sessions and previously delivered ID tokens have independent lifetimes. |
| Remove a credential | Only with another enrolled credential remaining. Retain the permanent reservation and advance the epoch to invalidate previous authority. If the last credential is suspect, suspend the account and verify recovery separately. |
| Cancel recovery | Advance the account revision to reject prior links, replacement grants and outstanding enrollment ceremonies. The displayed pending window is advisory. Successful use still requires all live checks. |
| Withdraw consent | Remove only the specified target and client consent. Recheck authorization on existing tokens. Withdrawal does not change the pairwise identifier. |
| Retry mail | Only reschedule an eligible outstanding delivery. Never extend its original authorization or delivery deadline. |

Administrator account actions target a different account. Self-service controls remain available. Neither the UI nor the API allows administrator impersonation, manual assignment of a user's passkey or granting consent for another person. An administrator may terminate a compromised account's authority. No administrator can read or mint a password or recovery link for an ordinary user.

## Inspection and operations

- The authenticated dashboard includes active and suspended users, registered and enabled clients, sign-in successes and failures, throttling, Flashlight readiness and delivery backlog. Mark incomplete totals. Separate process-local counters from shared data. Avoid unlimited identifier labels or login histories.
- Show operational settings from an explicit allowlist, including issuer and RP ID, lifetimes and limits, version, delivery health and public key metadata. Treat unseen SMTP outcomes as unknown. Keep secrets, private paths and TLS material out of responses. Startup configuration stays environment-only with no application arguments.
- Read and filter retained events by actor, target and action. Successful changes have atomic audit events. For rejected administrative changes record only a sanitized action and outcome, with authenticated actor and opaque target when safely resolved. Treat an uncertain commit as uncertain. A storage outage can prevent failure logging and must not grant authority. Monitor failures independently. No raw addresses, payloads, IP addresses, User-Agent strings or secrets in audit.
- Setup, administrative actions, browser messages and outgoing human mail follow the same language rules. Never translate identifiers or protocol values.
- For release qualification exercise two simultaneous setup grants and competing last-administrator changes, stale sessions and proofs, wrong role and target, deployment history changes, loss of response, client disable and re-enable, paginated reads, delivery retry, and Japanese and English browser flows.

The authorization and reauthentication checks follow the [OWASP authorization guidance](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html#validate-the-permissions-on-every-request) and [authentication guidance](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html#require-re-authentication-for-sensitive-features).
