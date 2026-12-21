# Client administration

This contract extends the [public identity and token rules](external-specification.md#public-identity) for [Issue #60](https://github.com/anaregdesign/flint/issues/60). All replicas use one encrypted registry per issuer.

## Self-service applications

An active user signs in and opens **Account → Developers** at `/account/clients`. This is a confidential, server-side Web application registration. Do not put the issued credential in a mobile app, SPA or public bundle. A registration does not confer staff privileges. Keep owned applications separate from the user's connected apps.

- `GET /api/clients` returns `{issuer, clients}` with only the current account's registrations, including disabled ones. Use the guarded session and account ID, never a supplied owner, email or external subject. Never return a secret, digest, internal owner ID or signing material. Keep the issuer and discovery URL available for setup.
- `POST /api/clients` uses strict same-origin JSON. Every change requires the active session and a fresh one-use passkey `proof` bound to that session, account revision and deployment history. Check the live policy and commit the change, proof consumption, audit event and receipt together. Do not replay writes automatically. Send all responses with `Cache-Control: no-store`.
- To create, send `action: "create"`, `proof` and `registration` containing only `client_name` and `redirect_uris`. Generate an independent unpredictable client ID and high-entropy secret. Require an unused ID. Store only the SHA-256 secret digest. Set the immutable owner from the session. Enable the client with `client_secret_basic`, Authorization Code, S256 PKCE and `openid` only. Never accept user-supplied keys, secrets, scopes, claims, owner labels, approval flags, native mode, first-party status, API access, refresh grants, recovery policy, service links, event or logout endpoints. No server-side fetch is made to a callback.
- Require a nonempty trimmed name of at most 80 UTF-8 bytes without control or bidi control characters. Require one exact HTTPS callback up to 512 bytes with an ASCII DNS host distinct from the issuer host. Reject IP literals, wildcards, user information, queries and fragments. Treat client names and domains as unverified. Require the developer to control the callback and keep it free of open redirects. Show the destination separately from the name before consent. See [RFC 7591 §5](https://www.rfc-editor.org/rfc/rfc7591#section-5) and [RFC 9700 §2.1](https://www.rfc-editor.org/rfc/rfc9700#section-2.1).
- Apply cumulative limits of five registrations per account and 64 self-service registrations per issuer. Disabling an app or deleting its owner does not free a slot. Check both under the policy guard. Reject creation if the resulting JSON policy exceeds 128 KiB. The [storage limits](external-specification.md#atomic-changes) still apply. These ceilings protect the shared policy document. Size and monitor the issuer accordingly.
- For an existing registration send `action`, `proof`, `client_id` and the exact opaque `version` without registration data. The owner may **rotate** the secret of an enabled app, **revoke** its grants or **disable** it. Each advances both version and revocation epoch. Rotation also invalidates the previous secret. Names and redirects are immutable. Register a new client for a different destination. Only an administrator or trusted automation can re-enable, and only for an active owner. Their remaining actions on these clients are disable and revoke. No operator can retrieve or rotate their secrets.
- Suspend or delete an owner and disable all their enabled registrations atomically, including revocation. Guard the account and registry against concurrent create and re-enable. Reinstatement alone leaves the clients disabled. No ownership transfers or ID reuse.
- Return HTTP 200 with `{client, client_secret}` exactly once after confirmed creation or rotation. Other successes contain only `client`. Keep the secret solely in the immediate response and transient page state. Clear it on dismissal, navigation or another action. Never put it in URLs, telemetry, audit, receipts or browser storage. On lost response reload the list and rotate with fresh proof. Reject malformed or disallowed inputs with 400, absent authority with 401, stale writes with 409, capacity exhaustion with 429 and unresolved outcomes with 503. Treat unknown and other owners' clients alike.

## Operator registrations

### Access and data

- Read the inventory through an authenticated, active administrator session. Check the current administrator role at the same guarded read as the inventory. Read-only issuer key metadata includes the key ID, signing algorithm, active status and any minimum retention deadline. Private keys, client secrets and their digests stay out of the read model.
- Require a fresh, single-use passkey proof bound to this administrator, session and account version for every browser write. Guard the current account, role, session, proof, deployment and policy. Commit the policy update, proof consumption, audit event and receipt in one transaction. Report success only after confirmation. A rejected or uncertain write must not disclose a secret.
- Keep each client ID and its owner immutable, including after disablement. For operator registrations, use `owner` as an operator-assigned label attesting common administrative control for API targeting. Independently verify the callback and permissions on creation and edit. Check exact HTTPS redirects, scopes, claim mapping and authentication. A label alone cannot prove ownership. Multiple callback hosts are allowed. No registration operation changes a subject.

### Operator changes and revocation

Each client has a monotonically increasing registration version and a distinct revocation epoch. Present the exact current version on every change to an existing client. Reject a stale or missing version and fail closed before either counter overflows. A version change invalidates pending authorization transactions and unspent codes for that client.

| Action | Required state | Atomic result |
| --- | --- | --- |
| Create | Unused ID and approved registration | Create an enabled client at version 1 and epoch 0. |
| Edit | Approved registration with unchanged owner | Replace registration fields and increment the version. Keep the enabled state and epoch. |
| Disable | Enabled | Disable and increment both counters. |
| Enable | Disabled with current approval | Enable and increment the version. Preserve the advanced epoch. |
| Revoke | Existing client | Increment both counters without changing the enabled state. |
| Rotate | Basic authentication | Replace the secret digest and increment the version. Keep the enabled state and epoch. |

A UserInfo token carries the client epoch observed at authorization. Exchange checks the original client version and epoch. UserInfo checks the current enabled state and requires an exact epoch match in addition to the [existing authority checks](external-specification.md#userinfo-disclosure). Explicit revocation and disablement invalidate previously issued UserInfo tokens permanently, including after re-enablement. They leave other clients, the issuer session, consents, prior ID tokens and application-owned sessions independent. Operator-client edits and secret rotation preserve standalone UserInfo tokens issued without a refresh family subject to current approval, the frozen grant and [current connection and consent generations](connections.md). The `first_party` field supplies no consent. A first-party confidential client can separately opt into the current recovery protection check. Personal claims require consent for every client. Recheck authority on every use.

- For `client_secret_basic`, generate an independent high-entropy secret on creation, explicit rotation and transition from `private_key_jwt`. Store its SHA-256 digest only. Return the raw value once in the confirmed write response. An ordinary Basic edit preserves the digest. A stale retry cannot recover the value. If delivery fails, reload the current version and rotate again.
- For `private_key_jwt`, accept only the client's public [RS256 verification keys](integration.md#client-authentication). Editing the JWKS replaces the trusted set. Switching away from Basic discards its digest. Issuer key rotation remains an operator-controlled [signing-file change](integration.md#change-registrations-and-signing-keys).

### Optional client features

The editable registration and the client view include the [OAuth options](oauth.md#registration) when configured. Approve each `management_uri`, `support_uri`, `events_uri`, `backchannel_logout_uri` and each entry in `post_logout_redirect_uris` individually. Ensure the recipient controls every destination. The API audience in `resource_client_id` must be a confidential operator client with the same verified owner. Use `allow_refresh` to permit offline access and `check_recovery` for an approved first-party recovery policy check. Keep all three permissions disabled unless requested.

For a public native client, choose `none` and a claimed HTTPS redirect. Never issue a secret, register client signing keys or grant introspection to a public client. Changing between public and confidential requires a new client ID. A pending logout confirmation, API grant or refresh family requires an unchanged client version. API access also requires an unchanged target version. Reauthorize after edits or key rotation affecting either registration.

When `FLINT_MANAGEMENT_TOKEN_FILE` is configured, a trusted automation client may GET or POST `/operator/clients` with its own Bearer credential and no Origin header. Use the [same commands](#administrator-browser-api) without a passkey proof. Keep this endpoint private. Each change uses the same registration validation, version preconditions, guarded writes, audit and one-time secret response as browser administration. Re-read inventory after a lost response.

## Replicas and configuration

The configured client file and signing key file remain mandatory. Preserve their independent revision and fingerprint checks. Keep client administration in the issuer's encrypted, guarded policy record. Retain the original file entry fingerprint and enabled state for a file-backed client when it first becomes managed through the Web UI. Keep a distinct absence marker for Web-created clients.

1. Reopening an unchanged file loads the live policy, including all revocations. A higher file revision may update unrelated file-managed entries, with the same ownership, version, epoch and disablement rules. A lower revision or different content at the same revision fails startup.
2. Reject attempts to change or remove the original file row of a Web-managed client or to introduce a file row for a Web-created client. Edit those clients through the Web UI or authorized client automation. Do not silently revert live settings, credentials or epochs.
3. Every replica reads the live policy and checks its file identity inside the decision transaction. A Web edit does not require a restart. Stale replicas and conflicting in-flight writes fail closed. Revalidate before attempting a new decision. Use the effective inventory for consent display and deletion cleanup. Reject changes exceeding the [Flashlight operation budget](external-specification.md#atomic-changes) without partial updates.

## Administrator browser API

Apply the [self-service moderation restrictions](#self-service-applications) to account-owned clients.

`GET /api/admin/clients` returns `clients` and `keys` arrays. A client view contains `client_id`, `client_name`, `version` as an opaque string, `enabled`, `owner` for operator clients or `self_service: true` for account-owned clients, `redirect_uris`, `scopes`, `claims`, `first_party`, `token_endpoint_auth_method` and optional public `jwks`. Each issuer key has `kid`, `alg`, `active` and an optional RFC 3339 `keep_until`.

`POST /api/admin/clients` accepts `action` (`create`, `edit`, `disable`, `enable`, `revoke` or `rotate`), `client_id`, `version` (empty for creation) and `proof`. Only creation and editing include `registration`. It contains the editable fields, owner label and `approved: true`. Omit derived fields, enabled state and secrets. The response contains `client` and, only for a newly generated Basic secret, `client_secret`. Never persist that value in browser storage, URLs or audit records.
