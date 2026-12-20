# Invitations, offline recovery and external sign-in

[Issue #56](https://github.com/anaregdesign/flint/issues/56) extends [account registration and recovery](external-specification.md#account-lifecycle). Keep every replica on the same policy and provider configuration. Apply the existing HTTPS, origin, JSON, rate limit, transaction, receipt, audit and private-response rules. Never log browser cookies, authorization parameters, email addresses, code lists, credentials or provider responses.

The public `GET /api/access-options` response contains `invitation_only` and `external_issuer`. An empty issuer means external sign-in is disabled. Eligible users can read `GET /api/access-status` for their own `linked` flag and `remaining` code count. No endpoint returns the external subject or a stored code.

## Invitations

Set `FLINT_INVITATION_ONLY=true` to restrict registration. Omission or `false` keeps public signup open. In restricted mode, reject public signup with HTTP 403 independently of the mailbox. Check the invitation marker before mail delivery, link verification and both stages of enrollment. A pending public signup cannot be completed while this mode is active. Existing sign-in, recovery and first-administrator setup remain available.

1. A full administrator opens **Users → Invite a new user** and verifies their passkey. `POST /api/admin/invite` takes `email` and a fresh, session-bound `proof`. An existing mailbox owner causes HTTP 409. The general admission pool and `FLINT_SIGNUP_PAUSED` also apply to invitations.
2. Commit the new pending ordinary account, expiring invitation link, signup email intent, audit event, receipt and proof consumption together. A confirmed response means the message was queued. A pending invitation does not reserve the address.
3. The recipient follows the normal single-use email confirmation and first passkey enrollment flow. Use the existing link and grant deadlines. A pause blocks new requests and leaves invited links usable until expiry. Only the first successful enrollment can claim a verified address. No application membership or role follows an invitation.

## Offline recovery

Only an active ordinary user with email recovery enabled and no delegated staff role can use offline codes or an external identity. Administrators, staff and protected users follow [independent recovery](self-service.md#recovery-protection). Granting a privileged role, enabling recovery protection, replacing credentials on recovery or deleting an account clears both alternatives in the same transaction. Restoring old data must preserve retirements and consumed codes.

1. In **Passkeys → Recovery codes**, verify a passkey to generate or revoke a batch. `POST /api/recovery-codes` takes `action` (`replace` or `revoke`) and `proof`. Replace the entire set, advance the account revision, enqueue a security notification, audit and consume the proof atomically. Return eight independently generated 128-bit Base32 codes once after confirmed replacement. Retain only keyed account-bound digests. If the response is lost, check the current status and generate a fresh set.
2. Save codes offline. On **Recover access → Use a recovery code**, submit the current email and an unused code by `POST /api/recover-by-code`. Verify the exact current owner, account policy and code in one guarded transaction. Return the same authorization error on an absent or ineligible account or an incorrect code. Remove the code, advance the revision, issue a short-lived `recovery` grant and audit the exchange in that batch. Concurrent requests for one code have at most one winner.
3. Enroll a new passkey through the existing replacement ceremony. An interrupted ceremony leaves the redeemed code spent and old passkeys intact. Successful replacement retires all other codes, the external link, prior credentials and previous session authority. Require a new sign-in.

## External sign-in

The operator can configure one trusted OpenID Provider. Register the exact callback `https://<issuer-host>/external/callback` for the authorization code flow. Use the actual issuer origin, including any nonstandard port. Mount a private JSON file of at most 64 KiB and set `FLINT_EXTERNAL_OIDC_FILE` to its path. Omit the variable to disable the provider. The following example shows the file format.

```json
{
  "issuer": "https://accounts.example.org",
  "client_id": "flint",
  "client_secret": "<provider-issued secret>",
  "token_endpoint_auth_method": "client_secret_basic"
}
```

The default method is `client_secret_basic`. Configure `client_secret_post` explicitly if required. Pin a different HTTPS issuer without query, fragment or user information. Validate provider settings at startup and discover endpoints on demand. Keep replica and provider clocks synchronized. The provider must support PKCE S256, fresh authentication with `prompt=login` and `max_age=0`, a signed ID token with `auth_time`, one audience and an exact `nonce`. Qualify the actual provider, key rotation, callback and gateway before enabling this option. A provider outage leaves passkey sign-in available.

- To link, sign in to an existing account, open **Passkeys**, verify a passkey and authenticate at the provider. `POST /api/external/begin` with `action=link` takes a fresh proof. For `action=login`, omit proof and optionally supply the pending RP `flow`. Request only `openid`. Generate independent state, nonce, browser secret and PKCE verifier. Keep the verifier server-side. Bind the pending record to the current history, issuer, provider client, prior session digest, browser secret digest and deadline. A link also binds account, revision and proof. Starting another attempt replaces the external browser cookie.
- On `GET /external/callback`, require the exact state and separate secure, host-only, HttpOnly browser cookie. Check the provider issuer if supplied. Use verified HTTPS and reject HTTP redirects during discovery, exchange and key retrieval. Validate the ID token signature, issuer, audience, authorized party when present, nonce, authentication time, issue time, expiry, subject and any access token hash. Discard provider tokens after verification. Continue only to a local path. A pending RP transaction still requires its own browser binding and registration checks.
- Linking rechecks the original active session, account revision, single-use proof, deadline and eligibility. Consume the proof and flow while creating both sides of an unused binding, advancing the account revision and recording the change and notification. Store a private digest of the exact provider `(iss, sub)` and a reverse ownership record. Never infer a match from an email address or profile. Require unlink before switching providers.
- External sign-in requires the current eligible owner and matching reverse binding established before the flow. Consume the flow, replace the browser session and audit login atomically. An external assertion cannot authorize protected edits. A failed or canceled exchange leaves the old session unchanged. Inspect the current state after an uncertain result.
- `POST /api/external/unlink` takes a fresh passkey `proof`. Remove both directions of the link, advance the account epoch and revision, queue the security notification and audit atomically. The user signs in again. Removing the provider configuration disables new sign-in attempts and still permits explicit unlinking. Reconcile current bindings during restore.
