# Client and sector administration

This contract extends the [pairwise identity and token rules](external-specification.md#pairwise-identity) for [Issue #23](https://github.com/anaregdesign/flint/issues/23). Each issuer has one effective registry shared by all replicas. Every decision checks the current registration for that issuer and client.

## Access and data

- Read the inventory through an authenticated, active administrator session. Check the current administrator role at the same guarded read as the inventory. Read-only issuer key metadata includes the key ID, signing algorithm, active status and any minimum retention deadline. Private keys, client secrets and their digests stay out of the read model.
- Require a fresh, single-use passkey proof bound to this administrator, session and account version for every browser write. Guard the current account, role, session, proof, deployment and policy. Commit the policy update, proof consumption, audit event and receipt in one transaction. Report success only after confirmation. A rejected or uncertain write must not disclose a secret.
- Identify clients by their exact, immutable client IDs. Display each sector, its owner label and every member, including disabled clients. Never delete or recycle a client, sector ownership record or pairwise assignment. No administrative operation changes an existing subject.
- Require an explicit approval of control and permissions on creation and registration edits. The administrator attests to independently verified operator approval when submitting the form. Flint cannot establish ownership from a label alone. Validate HTTPS callbacks, the pairwise subject type, scopes, claim mapping, client authentication material and [sector evidence](external-specification.md#sector-registration). A common owner label records the operator's verified control. Reject mismatched ownership even if every previous client is disabled. Changes of sector or owner require a new registration in a different eligible sector.
- For a browser-supplied sector manifest, use a direct, certificate-verified HTTPS request to the approved host. Refuse redirects, local and private network destinations and invalid responses. Resolve and connect to the checked address on the same dial. Preserve exact callback matching. With an omitted manifest, a single callback host suffices for local development.

## Changes and revocation

Each client has a monotonically increasing registration version and a distinct revocation epoch. Present the exact current version on every change to an existing client. Reject a stale or missing version and fail closed before either counter overflows. A version change invalidates pending authorization transactions and unspent codes for that client.

| Action | Required state | Atomic result |
| --- | --- | --- |
| Create | Unused ID and approved registration | Create an enabled client at version 1 and epoch 0. |
| Edit | Approved registration with unchanged sector and owner | Replace registration fields and increment the version. Keep the enabled state and epoch. |
| Disable | Enabled | Disable and increment both counters. |
| Enable | Disabled and sector evidence revalidated | Enable and increment the version. Preserve the advanced epoch. |
| Revoke | Existing client | Increment both counters without changing the enabled state. |
| Rotate | Basic authentication | Replace the secret digest and increment the version. Keep the enabled state and epoch. |

A UserInfo token carries the client epoch observed at authorization. Exchange checks the original client version and epoch. UserInfo checks the current enabled state and requires an exact epoch match in addition to the [existing authority checks](external-specification.md#userinfo-disclosure). Explicit revocation and disablement invalidate previously issued UserInfo tokens permanently, including after re-enablement. They leave other clients, the issuer session, consents, prior ID tokens and application-owned sessions independent. Ordinary edits and secret rotation preserve standalone UserInfo tokens issued without a refresh family subject to current approval, the frozen grant and [current connection and consent generations](connections.md). The `first_party` field supplies no consent. A first-party confidential client can separately opt into the current recovery protection check. Personal claims require consent for every client. Recheck authority on every use.

- For `client_secret_basic`, generate an independent high-entropy secret on creation, explicit rotation and transition from `private_key_jwt`. Store its SHA-256 digest only. Return the raw value once in the confirmed write response. An ordinary Basic edit preserves the digest. A stale retry cannot recover the value. If delivery fails, reload the current version and rotate again.
- For `private_key_jwt`, accept only the client's public [RS256 verification keys](integration.md#client-authentication). Editing the JWKS replaces the trusted set. Switching away from Basic discards its digest. Issuer key rotation remains an operator-controlled [signing-file change](integration.md#change-registrations-and-signing-keys).

## Optional client features

The editable registration and the client view include the [OAuth options](oauth.md#registration) when configured. Approve each `management_uri`, `support_uri`, `events_uri`, `backchannel_logout_uri` and each entry in `post_logout_redirect_uris` individually. Ensure the recipient controls every destination. The API audience in `resource_client_id` must be a confidential client with the same owner and sector. Use `allow_refresh` to permit offline access and `check_recovery` for an approved first-party recovery policy check. Keep all three permissions disabled unless requested.

For a public native client, choose `none` and a claimed HTTPS redirect. Never issue a secret, register client signing keys or grant introspection to a public client. Changing between public and confidential requires a new client ID. A pending logout confirmation, API grant or refresh family requires an unchanged client version. API access also requires an unchanged target version. Reauthorize after edits or key rotation affecting either registration.

When `FLINT_MANAGEMENT_TOKEN_FILE` is configured, a trusted automation client may GET or POST `/operator/clients` with its own Bearer credential and no Origin header. Use the [same commands](#browser-api) without a passkey proof. Keep this endpoint private. Each change uses the same registration validation, version preconditions, guarded writes, audit and one-time secret response as browser administration. Re-read inventory after a lost response.

## Replicas and configuration

The configured client file and signing key file remain mandatory. Preserve their independent revision and fingerprint checks. Keep client administration in the issuer's encrypted, guarded policy record. Retain the original file entry fingerprint and enabled state for a file-backed client when it first becomes managed through the Web UI. Keep a distinct absence marker for Web-created clients.

1. Reopening an unchanged file loads the live policy, including all revocations. A higher file revision may update unrelated file-managed entries, with the same ownership, version, epoch and disablement rules. A lower revision or different content at the same revision fails startup.
2. Reject attempts to change or remove the original file row of a Web-managed client or to introduce a file row for a Web-created client. Edit those clients through the Web UI or authorized client automation. Do not silently revert live settings, credentials or epochs.
3. Every replica reads the live policy and checks its file identity inside the decision transaction. A Web edit does not require a restart. Stale replicas and conflicting in-flight writes fail closed. Revalidate before attempting a new decision. Use the effective inventory for consent display and deletion cleanup. Reject changes exceeding the [Flashlight operation budget](external-specification.md#atomic-changes) without partial updates.

## Retiring preferred_username

The four optional claims are `nickname`, `picture`, `locale` and `zoneinfo`. Disallow `preferred_username` in new and changed registrations. On upgrade, preserve an unchanged file row's fingerprint, omit the retired claim from the effective registration, remove it from managed registrations and advance affected client versions to invalidate pending flows and codes. A Web-managed file baseline must stay byte-for-byte equivalent in policy content. An operator can remove the claim from a file-only registration with a higher revision. Filter the retired claim from previous consent and token decisions. The next consent write drops the legacy entry. Subjects are unchanged.

## Browser API

`GET /api/admin/clients` returns `clients` and `keys` arrays. A client view contains `client_id`, `client_name`, `version` as an opaque string, `enabled`, `sector`, `sector_owner`, `redirect_uris`, optional `sector_identifier_uri`, `scopes`, `claims`, `first_party`, `token_endpoint_auth_method` and optional public `jwks`. Each issuer key has `kid`, `alg`, `active` and an optional RFC 3339 `keep_until`.

`POST /api/admin/clients` accepts `action` (`create`, `edit`, `disable`, `enable`, `revoke` or `rotate`), `client_id`, `version` (empty for creation) and `proof`. Only creation and editing include `registration`. It contains the editable fields, owner label and `approved: true`. Omit derived fields, enabled state and secrets. The response contains `client` and, only for a newly generated Basic secret, `client_secret`. Never persist that value in browser storage, URLs or audit records.
