# Flint external specification

Flint is a lightweight, self-hosted OpenID Connect (OIDC) Provider for server-side Web applications and registered native clients. The original release contract comes from [Issue #2](https://github.com/anaregdesign/flint/issues/2). It includes the persistence decision in [Issue #1](https://github.com/anaregdesign/flint/issues/1) with the current Flashlight API. The [verification record](verification.md) distinguishes Lean guarantees, assumptions and release tests.

[Issue #52](https://github.com/anaregdesign/flint/issues/52) adds four normative sections. Review them together with this document.

- [Shared issuer](shared-issuer.md) defines membership, the 60-second relying party revocation bound, deletion follow-up, admission budgets and private monitoring.
- [Client connections](connections.md) defines exchange, consent, disconnection and stale grant rejection.
- [Personal security](self-service.md) defines session management, key loss and protected recovery.
- [Browser journeys](browser-journeys.md) defines the requesting app, registration and recovery handoff, user controls and confirmations.

The [OAuth and logout contract](oauth.md) for [Issue #56](https://github.com/anaregdesign/flint/issues/56) specifies native client registration, API audiences, refresh rotation, introspection, revocation and coordinated logout.

The same extension covers [account decisions and deletion](account-center.md), [access options](access-options.md) and [shared service operations](platform.md). Review these sections with the existing authority and persistence rules.

[Asynchronous operations](commands.md) define Server admission, Worker execution and completion for [Issue #82](https://github.com/anaregdesign/flint/issues/82). They supersede the [archived delivery](legacy-delivery.md) and [wake](wake.md) contracts.

[Delivery across replicas](scale.md) defines the opt-in release checks for [Issue #78](https://github.com/anaregdesign/flint/issues/78).

[Delivery over SubscribeMany](subscribe-many.md) defines the cross-partition release checks for [Issue #76](https://github.com/anaregdesign/flint/issues/76).

## Responsibility and trust boundaries

- One logical Flint instance has one stable HTTPS issuer URL and many clients. The issuer operates signup, authentication, account recovery, Flint sessions, client registration and token issuance. Every replica uses the same issuer, registration state, signing key set and Namespace history.
- Flint is the project name. Each issuer has a separate public service name and visual theme. [Appearance settings](administration.md#issuer-appearance) change presentation while preserving the issuer URL, WebAuthn origin and RP ID, client names, credentials, account identifiers, authorization and public subjects.
- The configured URL, Discovery `issuer` and ID token `iss` must match exactly. Treat [local and production deployments](architecture.md#local-development-and-production) as independent issuers. Validate the full configured WebAuthn origin, including any nonstandard port. The deployment examples use the issuer host alone as the RP ID. [OIDC Discovery §4.3](https://openid.net/specs/openid-connect-discovery-1_0.html#ProviderConfigurationValidation) · [WebAuthn RP ID](https://www.w3.org/TR/webauthn-3/#rp-id)
- Each participating service can use Flint alongside other providers. Each application chooses the providers and their presentation, authorizes its users and owns its local sessions. An independent operator can run Flint at a different issuer. Each issuer administers its own accounts, credentials, subjects and keys. Only an existing user can explicitly link a verified external identity under the [access options](access-options.md) contract. Never merge accounts by email.
- Register each client with exact HTTPS redirects, approved scopes, permitted claims and a server-enforced authentication method. Validate current authority before issuing or exchanging a code. An account holder can [register a confidential Web client](client-administration.md#self-service-applications) without operator privileges.

## Public identity

[Issue #60](https://github.com/anaregdesign/flint/issues/60) selects the [OIDC Core §8 public subject type](https://openid.net/specs/openid-connect-core-1_0.html#SubjectIDTypes). Discovery advertises only `subject_types_supported: ["public"]`. Omission at registration selects `public`. Reject other values, unknown registration fields and authorization-time identity overrides. Public subject type and public client authentication are independent.

Every client of one issuer receives the same `sub` for one account. This permits cross-application correlation even with `openid` alone. Require an explicit first connection for each account and client. Disclose this property and the destination before approval. A public subject confers no permission, membership, client ownership or API access. Preserve per-client audience validation and consent, including for clients operated together.

Use a fresh Namespace, a new issuer identity for a replacement deployment and newly registered clients. Refuse incompatible deployment and registry formats. Do not convert old identifiers, grants, consent, registrations or jobs. No mixed versions, automatic linking or in-place downgrade. See the [deployment boundary](shared-issuer.md#deployment-boundary).

### Subject stability

- Keep internal account IDs separate from external identifiers. Allocate one opaque, unpredictable, nonempty, case-sensitive ASCII `sub` of at most 255 characters per (issuer, account). Do not encode personal information or reveal a reversible account identifier. Verify both permanent indexes on lookup.
- Within an issuer a subject belongs permanently to one account. Preserve the binding across email and credential changes, recovery, suspension, reinstatement, signing key rotation and restore. Never recycle an account ID or a subject. Keep non-reassignment evidence after deletion. Fail the operation if uniqueness cannot be established.
- ID tokens and successful UserInfo responses always include `sub`. Use the same binding for a given authorization. Clients must discard UserInfo data if its `sub` is missing or differs in any character from the validated ID token. The stable application identity is the exact pair `(iss, sub)`. An identical subject string at another issuer identifies a separate principal. [OIDC Core §§2, 5.3.2 and 5.7](https://openid.net/specs/openid-connect-core-1_0.html#ClaimStability)

## Account lifecycle

### Registration and credentials

- Web signup is open by default. An issuer can enable [invitation-only registration](access-options.md#invitations) or pause new requests. Public signup and recovery requests give a generic response regardless of account existence. Rate-limit sends, resends and verification attempts. An expired or spent link requires a new request.
- Send a short-lived, single-use confirmation link to the proposed email. Opening any confirmation or recovery link with GET only displays a page. An explicit protected action consumes the link and creates a short-lived, single-use authorization for the corresponding enrollment or change. Bind it to the issuer, purpose, account or pending signup, address and relevant version. A recovery authorization for an old address cannot survive a change. No link authorizes ordinary login.
- Activate a pending account only after verifying that address and registering the first verified WebAuthn passkey. Consume the enrollment authorization at activation. Reserve the verified address and credential ID atomically with activation. Pending requests confer no ownership. Enforce one owner per issuer and email, including suspended accounts. Use the validated mailbox address with a lowercase ASCII domain and exact local part as the comparison key. Do not infer provider-specific aliases.
- Login requires a verified passkey or a fresh [explicitly linked provider assertion](access-options.md#external-sign-in) on an eligible active account. This profile has no password login. Allow multiple passkeys. Require fresh passkey reauthentication for additions, removals and email changes. Never remove the last enrolled key through an ordinary edit. At each enrollment reserve a credential ID that has never been used by any account at this issuer. Retain a non-authorizing reservation after removal, recovery or deletion.
- Changing email requires verification of the new address, an atomic transfer of the reservation, and notification to the old address. Reject an address already held by another account. Changing email does not change the subject.

### Recovery, suspension and deletion

- An active ordinary user with mailbox recovery enabled who has lost every passkey can use the verified mailbox to authorize enrollment of a new passkey. An [unused offline recovery code](access-options.md#offline-recovery) can authorize the same replacement without access to the mailbox. No proof of loss is required. Administrators, delegated staff and ordinary users who have disabled mailbox recovery require independent, non-email verification. All paths require an active account.
- Bind a recovery link to the current account version at issuance. Consume it only for a fresh enrollment authorization with its own secret, purpose and deadline. Carry the original account ID, verified address, account version, issuer and history into that authorization. Check the stored purpose at each step. Any account record update invalidates both outstanding stages, even if the address changes back. A profile-only edit leaves the account version unchanged.
- For administrators, delegated staff and protected ordinary users, the independent verification procedure issues a single-use enrollment authorization bound to that account, account version, issuer and history, with a purpose specific to the account policy and a deadline. Reject mailbox evidence for both issuance and redemption. The same replacement and revocation rules apply to all recovery paths.
- At successful replacement, consume the enrollment grant, reserve the new credential, replace the current credential set, advance the account security epoch and record the change atomically. Revoke every old credential, Flint session, authorization code, access token and refresh family for this account. Notify the user and require login with the replacement passkey. Preserve the account ID and all existing subjects. Failed enrollment leaves the old credentials in place.
- Suspension blocks authentication and recovery and advances the security epoch. Reinstatement does not roll it back. An operator handles deletion requests. Deletion is terminal, revokes access and releases the email reservation if held. Registering again with the same address creates a new account with new subjects.
- Check the active account, account ID and current security epoch for sessions, codes, access tokens and refresh families. An epoch change invalidates arbitrarily many old records without enumerating them. Never wrap or reset an epoch within an account's lifetime. Already delivered ID tokens and application sessions have independent lifetimes.

## Minimum user data

An email address is the only personal detail the user must enter at signup. The first passkey is also required for activation. Users can sign in and recover without ever creating a profile. [Issue #4](https://github.com/anaregdesign/flint/issues/4)

| Record | What Flint retains |
| --- | --- |
| Pending signup | Opaque account ID, proposed address and provisioning role until activation or expiry. Public signup always creates an ordinary account. |
| Active or suspended account | Opaque account ID, current verified email, account status, Flint administrator flag, delegated staff role, mailbox recovery preference, security epoch, current credential references, optional offline code digests and external identity reference. Derive email verification from activation and verified address changes. |
| Passkeys | An opaque WebAuthn user handle and the credential records needed for verification, including credential IDs, public keys, optional private labels and creation times when known. Private keys, biometrics and device PINs stay outside Flint. [WebAuthn credential record](https://www.w3.org/TR/webauthn-3/#credential-record) |
| Optional profile | Only the four fields below, supplied by the account holder or initialized as specified at activation. Omit unset fields and remove the profile when its last value is cleared. |
| Related records | Public subject bindings and non-reuse reservations, per-client connections, generations and consent, time-limited authorization state, and the audit and recovery evidence required below. |

### Optional profile

Support `nickname` for display, `picture` as an explicit HTTPS URL or a [private thumbnail](platform.md#uploaded-pictures), `locale` as a language tag and `zoneinfo` as a time zone name. The server never fetches a user-supplied URL. Validate values before saving. Clearing a field or submitting an empty string removes the field. Never derive defaults from the mailbox. Never use a profile value for login, account linking or ownership.

Reject unsupported fields including `preferred_username` in profile updates and client registrations. Publish only the supported claims.

[Issue #47](https://github.com/anaregdesign/flint/issues/47) allows the browser completing the first passkey to send optional `initial_profile` fields `locale` and `zoneinfo` in `POST /api/passkeys/finish` for signup and administrator setup. Explain the automatic settings and how to edit or clear them. Select the first valid canonical BCP 47 tag from `navigator.languages`, then try `navigator.language`. Use the IANA time zone reported by `Intl.DateTimeFormat`. Validate each independently on the server, ignoring missing or unusable hints. Store only the resulting fields at activation, skipping an empty profile. Never reinitialize an existing account, including on recovery, added passkeys, language changes or login. Do not retain a preference list or other device data.

The editor offers searchable language tags and IANA time zones. Group regional variants under their primary language for browsing, with search and access to specific variants. Match a language by tag, native or localized name and a zone by city or current UTC offset. Store the selected identifier. An offset changes with daylight saving and cannot identify a zone. Preserve valid existing values that are outside the offered choices. Selection is optional and independent of the four interface languages.

Show a stable geometric SVG in the profile editor. Derive the private self-service `avatar_seed` from the random account ID allocated at registration using a domain-separated keyed digest. The same rule covers existing accounts without a migration. Render fixed shapes and colors locally. Never use a personal claim or expose the seed or generated image as `picture` or another OIDC claim. Preview a supplied HTTPS address only on explicit request from the browser without a referrer. Keep the local icon available on failure or removal.

Do not collect legal names, birth dates, gender, phone numbers, postal addresses or biographies. Applications own their public handles, bylines, permissions and content. They may use approved profile values as initial suggestions. Changes in Flint do not overwrite an application's own profile.

### Retention and deletion

- Keep temporary records only for their purpose. Expire abandoned signups and pending email changes. Keep old addresses only as long as required to deliver the change notification. Use an opaque account reference and version in recovery records to avoid retaining a superseded address. Bind consent to the issuer, account, client and claim, without copying the claim values. Never transfer it to a new account or another client.
- Keep account audit events to the necessary actor and target references, action, time and outcome. Exclude raw emails, profile values, credentials, access secrets, IP addresses and User-Agent strings. Do not build a login history in the account record. Bound rate-limit state separately.
- Deletion immediately replaces the account with an opaque ID tombstone, removes its profile and current credential material, releases email ownership and blocks all use of linked authority. Retain the permanent pseudonymous reservations required for non-reassignment. Do not retain the email in a tombstone or document key. Purge remaining per-account connection, consent and temporary records in bounded batches. Their continued physical presence must never grant access.
- Set and enforce retention limits for cleanup, notifications, audit, reconciliation records and backup copies before launch. Reapply deletions and field removals before a restored system serves traffic. Preserve the independent evidence needed for safe restore.

## Authentication and disclosure

### Registration terms

[Issue #48](https://github.com/anaregdesign/flint/issues/48) makes the issuer's [multilingual terms](administration.md#registration-terms) available before requesting a signup email and before enrolling the first passkey, including setup. Show a summary of service use, security and operational email, with the full text available on the same page. Follow the [display language](localization.md#registration-terms). Reading, retrying or changing language must preserve form state, grants and pending OIDC transactions without triggering any action. On lookup failure show an error and retry, without substituting another edition. Wait for the terms before ordinary signup proceeds. Keep first-administrator setup possible during a lookup failure.

Displaying terms alone creates no acceptance record. [Issue #56](https://github.com/anaregdesign/flint/issues/56) adds the [account center](account-center.md). Require explicit acceptance of the current custom edition for app authorization, code exchange and refresh. Keep the built-in templates informational. Archive every custom edition and expose an archived version only to its accepting account through the [history API](account-center.md#terms-decisions). Keep personal claim consent, service membership, recovery, email changes and announcements independent of terms decisions.

### Passkey sign-in

[Issue #45](https://github.com/anaregdesign/flint/issues/45) retires email selection for direct and OIDC login.

1. Send only `{"mode":"login"}` to `POST /api/passkeys/begin` for passkey sign-in. Reject the retired `email` field with HTTP 400 even when empty or null. Request a discoverable passkey with user verification and no credential list or account lookup.
2. At `POST /api/passkeys/finish`, the verified assertion selects the active account. Reject a retired `login-email` challenge with the generic authentication failure. Do not ignore the old restriction. Restart login from the updated page.
3. Only after a confirmed commit replace the session cookie and return an empty JSON object. Cancellation or rejection leaves the prior session in place. This does not change email verification, scopes, claims or consent.

The login page removes only the obsolete `flint.loginEmails` storage key on a best-effort basis. Never read or save address suggestions. Login must work when storage is unavailable. Upgrade the Web app and server together, as described in [operations](operations.md).

### Browser flow

- Direct signup ends at a completion page. For application-initiated signup or recovery, preserve the requesting browser's original OIDC transaction. Resume only after authentication and revalidation of the pending transaction, client and redirect. A different browser may complete the email step. It must not acquire the original browser's transaction. The user can resume in the original browser or initiate a new login. Restart if the transaction expired.
- Permit same-browser SSO across approved clients. Require a valid browser binding and current account authority. Store the two session limits in effect at authentication with the session. Require `auth_time ≤ last_activity ≤ now`. Expire the session at the earlier of last activity plus idle timeout and authentication time plus maximum lifetime. At equality the session has expired. Validate both deadlines before recording authenticated activity. Only the idle deadline can advance. Never revive an expired session, even if cleanup is pending or later configuration permits a longer lifetime.
- `prompt=login` and `max_age=0` require fresh authentication. For positive `max_age`, reuse is possible while elapsed seconds are at most that age. When `max_age` is requested, include `auth_time` for the last successful authentication. Reuse preserves that time and fresh authentication replaces it. Honor `consent` and `select_account`. Mixing `none` with other prompts is invalid. Silent requests never open UI. If interaction is needed, return the applicable error such as `login_required` or `consent_required`. [OIDC Core §3.1.2](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest)
- For combined interactive prompts, satisfy every requested interaction for the final selected account before issuing a code. A challenge only identifies the next interaction. Changing the selected account requires rechecking authentication and consent for that account. With `prompt=none`, missing or stale authentication takes precedence over missing consent.
- This profile supports `openid`, `email` and `profile`, plus the explicitly enabled [`api` and `offline_access` extensions](oauth.md#registration). Require `openid` and reject unsupported or unapproved scopes with `invalid_scope`. Resolve personal claims from requested scopes and client approvals before consent. Reject any resolved claim outside the [scope mapping](#userinfo-disclosure) or client approval with `access_denied`. Freeze the authorized scopes and only the selected claims in the grant. Require explicit confirmation for API and offline grants and enforce any required terms acceptance. Personal claims for every application require user consent for those claims and that client. An unconnected client requires explicit confirmation even with no personal claims.
- Application logout ends the local session. Ordinary Flint logout ends the Flint session. Confirming [RP-initiated logout](oauth.md#logout) also revokes grants derived from this login. For coordinated revocation enforce the [RP deadline](shared-issuer.md#revocation-deadline) on protected requests.

### UserInfo disclosure

Return the public `sub` on every successful UserInfo request. With `openid` alone, return only `sub`. The `email` scope can add `email` and `email_verified`. The `profile` scope can add only the four optional fields above. Keep these personal claims out of ID tokens. Omit missing claims entirely. [OIDC Core §§5.3.2 and 5.4](https://openid.net/specs/openid-connect-core-1_0.html#ScopeClaims)

Reject API tokens at UserInfo. Resolve the presented token to its stored issuer, client, account, epoch, subject, grant, expiry and history. Check the originating login deadline, end-session marker and applicable refresh family. Reject the entire request if the token is missing, expired or revoked, the issuer, history or account authority fails, the client is disabled or missing, or the ledger subject no longer matches the token. Require `openid` in both the grant and current client approval.

For each extra claim require the corresponding scope and claim in the token's grant, current client approval for both, and current consent for that grant generation. Sharing a subject never shares these permissions. Read consent by issuer, account and client. Recheck current values and authority on access. Omit an extra claim when the field is absent or its permission has been withdrawn, even under an existing token.

Require a current connected grant generation even for the subject alone. A change of client classification cannot relax consent. An older consent generation never authorizes extra claims after withdrawal, even after fresh consent. A disconnected grant never revives.

### OIDC web profile

- Provide Discovery, authorization, token, JWKS and UserInfo endpoints. Support Authorization Code Flow with mandatory PKCE `S256`. Advertise `S256` in `code_challenge_methods_supported`. Use `private_key_jwt` for client authentication by preference and `client_secret_basic` when required for interoperability. Only a registered public native client may use `none` with a claimed HTTPS callback and PKCE. [OAuth Security BCP](https://www.rfc-editor.org/rfc/rfc9700.html)
- Require an exact registered redirect URI. Reject invalid redirect targets locally. Bind the code to issuer, account and epoch, approved client and registration version, redirect URI, scopes, consent, authentication context, nonce when supplied, and the S256 challenge. Return the original `state` when provided. Check the registered client, its required authentication method, exact redirect, code lifetime, resource and verifier before exchange. Reject missing or mismatched bindings.
- On successful exchange issue a signed ID token and a short-lived access token for either UserInfo or the authorized API audience. Require a live, unrevoked record and current client and account authorization at UserInfo. Clients validate signature through Discovery and JWKS, exact issuer, audience, lifetime and applicable nonce and authentication claims. [OIDC Core §3.1](https://openid.net/specs/openid-connect-core-1_0.html#CodeFlowAuth)
- Redeem each code at most once. Reject every replay. When a separate request with the required client authentication proves the same client, code, redirect and verifier, revoke the derived access token or refresh family if still live, even for the loser of a concurrent exchange. Match the digest of the presented secret to the exact grant or spent-code key. A different code with otherwise identical bindings, a mismatched request or an internal receipt lookup cannot trigger revocation. [RFC 6749 §4.1.2](https://www.rfc-editor.org/rfc/rfc6749.html#section-4.1.2)
- Apply the [OAuth grant rules](oauth.md) to `/token`, `/introspect`, `/revoke` and `/end_session`. A token for one resource cannot authorize another.

## Flashlight persistence contract

Use the [Carabiner access contract](carabiner.md) on every role. The reference is [Flashlight Server v0.22.0](https://github.com/anaregdesign/flashlight/releases/tag/server/v0.22.0), [Flashlight Go SDK v0.17.0](https://github.com/anaregdesign/flashlight/releases/tag/sdks/go/v0.17.0), [Flashlight Protobuf v0.12.0](https://github.com/anaregdesign/flashlight/tree/pb/v0.12.0/pb) and [Hitch Store v0.24.0](https://github.com/anaregdesign/hitch/blob/v0.24.0/docs/configuration.md). Revalidate the contract on any upgrade, including patches. Flashlight servers are stateless. Hitch Stores own durability, replication and backup. Flint uses only the Flashlight Go SDK for persistence. Keep Hitch and Tarp out of Flint's Go dependency graph.

### Provisioning and reads

- [Issue #72](https://github.com/anaregdesign/flint/issues/72) assigns one explicit Namespace per issuer. Each product resolves `<product>.<namespace>`. For a new issuer set `FLASHLIGHT_NAMESPACE` and run `flashlight-init` once against empty storage. Declare [both synchronous indexes](flashlight.md#provision-an-issuer) on the `flint` collection. Register the same logical name in `FLASHLIGHT_NAMESPACES` and `WHISTLE_NAMESPACES` on every Carabiner replica. Authorize each Keyspace on every Hitch Store and, where applicable, on every Gateway. Configure the [selected route](flashlight.md#provision-an-issuer) on Flashlight.
- All Flint replicas use the same logical endpoint, [configured Namespace](#runtime-configuration) and history. Bind the SDK handle at startup. Use it for index probes, reads, guarded writes, administrative reads, progress and cleanup. Changing the Namespace leaves the collection name unchanged. Fail startup if either index probe fails. Never fall back to another Namespace on error.
- Every authorized Document client can access every Namespace registered on that endpoint. Share only among mutually trusted clients. Use private [mTLS](https://github.com/anaregdesign/flashlight/blob/server/v0.22.0/docs/mutual-tls.md), validate the server CA and hostname, and authorize exact client URI SANs for the Document role. Keep service certificates, Hitch coordinator credentials and OIDC signing keys separate.
- Encode document keys unambiguously within Flashlight's size and character limits. Use opaque keys for private data and digests for bearer secrets. Check stored bindings on lookup. Treat collisions as conflicts. Never put raw bearer secrets in logs, key names or operation receipts.
- Use a single-key `BatchGet` for point reads. Only an explicit missing result for the requested key establishes absence. A top-level `NOT_FOUND` can mean the Namespace is unregistered. Fail closed on an RPC error or malformed result. Separate reads may observe different commits. For a decision involving multiple mutable records, validate **all** dependencies in one guarded `Apply`, including read-only checks. No authorization decision depends on scans, projections or `Count`.
- Check expiry in Flint immediately before each submission and at each use. Require `now < expiry` on a trusted clock. This is a decision-time check. Flashlight provides no commit-time expiry predicate. Reject a stale result at use even if a write completed after its deadline. For [disposable records](commands.md#fj-06--quiescence-and-migration), opt into Flashlight TTL at the exact deadline rounded up to microseconds. Never authorize by physical presence or reclaim operation results, permanent reservations or pending obligations.

### Atomic changes

[Flashlight conditional operations and budgets](https://github.com/anaregdesign/flashlight/blob/server/v0.22.0/docs/database-design.md) govern all guarded writes.

- Submit 1–32 distinct keys per `Apply`. Use `sdk.Exists(false)` to create a reservation and `sdk.UpdatedAt(doc.UpdateTime)` on the mutation of an observed live record. For an unchanged dependency, use `sdk.CheckOperation` with its observed time. Use one operation per key. A timestamp is meaningful only for that key in that Namespace history. Multiple puts can share a timestamp.
- Respect the 256 KiB limit on each resulting document's encoded Protobuf `MapValue`, 4 MiB per encoded RPC request or response, and the expanded Hitch budget of 128 combined checks and mutations and 4 MiB per transaction, including index work. Reject oversized operations atomically. Never split an invariant across commits. Bound the credential set and record sizes at admission. Request and transaction limits can be reached before key count limits.
- Serializing guarded commits determines the winner across all replicas. Guard all mutable facts used for each decision. Include an operation receipt for every state change in the table to support uncertain-outcome reconciliation. External notifications follow durable success. For every queued change below, the Server publishes the complete command first. The Worker alone submits the business Apply. Recording notification intent means atomically binding the operation result to that immutable publication and its required effects. Never write a separate delivery queue to Flashlight.

| Decision | Changes and guards in one batch |
| --- | --- |
| Change a delegated role | Guard the active administrator, other active ordinary account and proof. Consume the proof, clear alternate access, protect recovery, advance epoch and revision and record audit and subscribed revocation together. |
| Update a thumbnail | Guard the current session, account and earlier image or absence. Save the re-encoded image or remove it with an audit event. |
| Subscribe or notify | Guard the account subscription snapshot. Update it on exchange, detach on disconnect or deletion and stage applicable notifications with their triggering mutation. Lease work under current history and registration checks before sending. |
| Activate or edit an account | Consume applicable one-use evidence, guard the account version, change ownership keys and credential reservations as needed, and write the account and audit event. On activation alone create any nonempty initial profile in this same batch. |
| Complete passkey login | Consume the current challenge, guard the active account version used to verify the assertion, update the credential, replace any prior session and create the new session together. |
| Register or change an owned app | Check the live account, session, proof, deployment and registry, including the exact version on changes. Commit proof consumption, the bounded policy change, audit and receipt together. Reveal a generated secret only after confirmation. |
| Suspend or delete an owner | Guard the registry and disable every enabled app owned by this account in the account transaction. Advance each affected version and revocation epoch. Reject competing changes. |
| Allocate a subject | Guard the active account and client registration. Create both the account-to-subject binding and the reverse subject reservation if absent. Reread the winning binding after a conflict. Keep both logical reservations permanently, including retired identifiers. |
| Consume an email link | Check the presented digest, stored purpose and original account or pending signup version. Delete the exact live link and create a fresh, purpose-bound enrollment or change authorization. Verify the original address, account or pending signup and version again on completion. |
| Invite | Recheck the active administrator, consume the proof and commit the pending account, expiring invitation, queued signup mail and audit event. |
| Exchange an offline code | Guard the verified owner and current policy. Remove the matched code, advance the revision and issue a short-lived replacement grant with audit. |
| Link or unlink a provider | Consume the current passkey proof, guard both directions of the mapping and commit the changes, notification intent and audit event. Consume the callback state on link. Advance the account epoch on unlink. |
| Complete external login | Guard the active account and its exact provider binding. Consume the pending flow and replace the session with its audit event. |
| Recover | Delete the recovery authorization, guard and replace the account at the version bound to that authorization, retire offline codes and external links, reserve the new credential, advance the epoch and record notification intent and audit event. |
| Exchange a code | Check the account version read during validation and the enabled client version bound to the code. Guard the current terms decision and connection. Update the connection marker and any pending deletion review, commit the connection and authorized claims, delete the exact code and create a fresh token record plus a spent-code record keyed by the code digest. Commit any event subscription and refresh family in that transaction. Keep redemption evidence through access token or family expiry. A suspension or client change that commits first invalidates a stale exchange. |
| Revoke on confirmed code replay | Read the spent record by key, validate the request bindings and guard that record while deleting the exact live token or family version. Reconcile any uncertain outcome. |
| Rotate a refresh token | Guard the client and any API target, account, terms, connection, subject, logout marker, handle and current family. Replace the family pointer and issue both fresh handles together. Confirmed reuse retires the family with audit. |
| Revoke a token | Match the requesting client and observed token or refresh handle. Delete the associated family when present. |
| Confirm RP logout | Consume the bound prompt, delete the live session, record the end-session marker through its absolute deadline and audit together. |
| Withdraw or disconnect | Guard account, session, the exact connection and any required proof or administrative authority. Remove the selected permissions or all permissions as requested. Advance the appropriate generations and update the connection marker with the audit and any notification intent. |
| Revoke all or report loss | Consume the proof, guard the session, advance the account epoch and revision, record audit and atomically remove and notify about a lost credential when requested. |
| Admit an email link request | The Worker guards address, lane, cooldown and peer charges together with the operation result, eligibility dependencies and any new link. Denial cannot issue a link. |
| Read UserInfo or introspect | Guard the token, account, client, any API target, connection, end-session marker, applicable family, subject binding and all consent and profile records used, including absence where relevant. A read-only check batch needs no mutation receipt. Discard the result on conflict or uncertain validation. |
| Edit a profile | Guard the active account and profile version or create the profile if absent. Remove cleared fields. Guard deletion of an empty profile against concurrent edits. |
| Accept a custom edition | Guard session, account, publication version and existing account decisions. Verify or archive the published text. Create the account-specific decision, update the bounded recent list and record audit. |
| Download data or request deletion | Guard account, session, proof and the registry and marker covering the connection inventory. Commit proof consumption and audit with any new case and notification intent before disclosing data or success. |
| Update or close a deletion case | Guard the administrator, proof, target account or tombstone and current case version. Check the registry for additions. Commit the new case version, proof consumption and audit together. |
| Publish or reset registration terms or an announcement | Guard the deployment, live administrator, session, fresh proof and current record or observed absence. Consume the proof, replace the whole edition under a fresh revision and record the audit event. For custom terms, guard immutable copies of both prior and new editions. |
| Change issuer appearance | Guard the deployment, live administrator, session, fresh proof and existing settings or observed absence. Consume the proof, replace both settings, advance the revision and record the audit event. |
| Suspend or reinstate | Guard the account, change its status and applicable epoch and record the audit event. |
| Change mail settings | Guard deployment, administrator, session, proof and settings version or absence. Commit the proof consumption, sealed settings (including SMTP trust and client credentials) or reset marker, audit and receipt together. Keep passwords, certificate material and keys out of the administrative projection. |
| Delete an account | Guard the account, replace it with its tombstone, release any email reservation, remove the bounded live credentials and record the audit event. Retire the terms and connection summaries, enqueue bounded decision cleanup and update any open case. Delete the observed profile version or check its absence with `sdk.CheckOperation(key, sdk.Exists(false))` in this batch. Recompute on conflict. Reserve enough transaction capacity even at the credential limit. |

Never reissue a consumed grant key, a retired credential ID or an expired token handle. Retain a durable non-reuse reservation or use an equivalent non-repeating allocator. An absence check alone cannot establish that a key never existed. Use independent, unguessable secrets. Store one-use grants, pending transactions and sessions in shared state. No replica relies on a sticky browser connection.

### Failures and restore

- For a new guarded write, a definite precondition failure (`ErrConflict`) leaves all mutations unapplied. Reread and revalidate before a new attempt. A deadline, lost response or `CommitOutcomeUnknown` may conceal a commit. Never blindly resubmit. Bind a unique operation ID to a digest of the authenticated request’s guarded changes and their observed dependencies in the same batch. Keep the operation receipt through reconciliation. Only a matching digest confirms the previous decision. A different digest means inconsistent evidence (`ErrUnavailable`). An absent or unreadable operation receipt leaves an unknown outcome (`ErrUnknown`). Neither case permits success or automatic resubmission. A repeated `Tx.Commit` on a closed transaction returns `ErrConflict` locally and says nothing about the original outcome. Never issue another success response for a spent grant. Start a fresh flow if the original response was lost. See the [delivery and receipt glossary](worker.md#delivery-and-receipt-glossary).
- Fence old writers and stop traffic before switching to an isolated [Hitch restore](https://github.com/anaregdesign/flashlight/blob/server/v0.22.0/docs/operations.md). Discard cached observations, update times and cursors. Assign a fresh history identifier and invalidate all prior ephemeral authorization state, including links, codes, sessions and access tokens. Reject in-flight operations from the old history.
- Restore the original issuer and reconcile every post-cut security change and permanent allocation using authoritative evidence outside the rollback boundary. Include deletions, revocations, client and credential changes, and retired identifiers. A snapshot alone cannot prove completeness. If the operator cannot establish continuity, keep the issuer offline. Do not reuse a subject to reconstruct a missing account.

## Administration and language

[Issue #23](https://github.com/anaregdesign/flint/issues/23) adds four normative sections. These are part of this contract.

- [Administration](administration.md) defines first administrator activation, protected role transitions, account controls, issuer appearance, registration terms, mail settings and monitoring. User-facing account events preserve role. Administrator actions require independent current authorization and every administrative write from the browser requires fresh passkey evidence.
- [Client administration](client-administration.md) specifies live registration, application ownership, key visibility and durable revocation. Disablement and explicit revocation invalidate prior access tokens even after re-enablement.
- [Administrative storage](admin-storage.md) specifies paginated discovery, guarded results, delivery retries and the initial offline roster census. Live authority always uses primary reads and version guards.
- [Language selection](localization.md) specifies Japanese, English, Spanish and French Web and mail experiences. Protocol values, subjects and the optional profile remain independent of presentation.

## Operations and release acceptance

[Private HTTP probes](health.md) report the status of each Server and Worker replica. Keep the issuer and Push routes separate from the probe listener.

Operators bootstrap the first administrator through trusted provisioning. Public signup cannot request or confer the administrator role. Operators and authorized administrators manage clients and account status. Operators rotate signing keys. Both review audit events for registration, recovery, account and client changes and key operations. During routine rotation publish distinct key IDs and keep old verification keys available until every ID token signed with them has expired. [OIDC signing key rotation](https://openid.net/specs/openid-connect-core-1_0.html#RotateSigKeys)

Before production enrollment fix the issuer URL and WebAuthn RP ID for that deployment. Before launch choose the service name, supported browsers, positive lifetimes and rate limits, resend intervals, clock policy, independent administrator recovery procedure and recovery time and data loss objectives. Require evidence of a recoverable allocation and security history regardless of the general data loss target. Validate signup, sign-in and recovery end to end on supported desktop and mobile browsers.

The following release tests apply together with the administrative qualification scenarios.

1. Register without an invitation, authenticate to a standard OIDC web client and recover with a new passkey. Confirm stable subjects, revocation of old authority, and a fresh subject after deletion and signup with the same address.
2. Check one subject across blog, social and independent partner clients, distinct issuers, ID token and UserInfo agreement, denied registration and failed exchanges. Exercise silent SSO, consent, timeouts and routine key rotation.
3. Stop one of two Flint servers mid-flow. With the shared backend and dependencies healthy, another server can finish pending work and accept new sign-ins. For two otherwise valid concurrent exchanges, require one successful commit and one denial under normal delivery. With lost replies, at most one exchange commits and both callers might miss the success response. Verify replay revocation independently of the exchange outcome. Exercise the single-consumption race for confirmation and recovery too. Store node failover is a separate qualification.
4. Exercise [verified SMTP delivery](administration.md#mail-settings) with the selected TLS mode, trust roots and authentication. Check that certificate errors and absent authentication capabilities prevent delivery. During mail outages retain passkey sign-in and give signup and recovery retry instructions. Test stale guards, expiry independent of cleanup, uncertain commits and a fenced restore including post-cut deletion and revoked credentials.
5. Sign up without a profile. Check independent claim permissions for two independent clients, clear the last field and withdraw consent under an existing token. Race a profile write against deletion and verify that restore cannot resurrect the data.
6. Change session limits with unswept expired sessions. Check both exact expiry boundaries and confirm that longer settings never restore access. Test an address change away and back during each recovery stage. Replay a different code with matching client, redirect and verifier and check that the original token remains live.

7. Exercise the [shared issuer acceptance cases](shared-issuer.md#qualification-boundary) and [browser cases](browser-journeys.md#browser-acceptance).

8. Exercise native HTTPS callbacks and PKCE, resource isolation, selective claim approval, confirmed logout, refresh rotation and replay across replicas, revocation, client edits, introspection and the absolute family deadline. Qualify app links and subscribed endpoints against the actual deployment.

## Implementation constraints

Follow the [repository architecture](architecture.md). Use three Go modules, Core, Server and Worker, and one Web application. The [stateless replicas and Push contract](worker.md) governs initialization, delivery and recovery. Use the designated Web application skill, Bun and [react-router-clean-architecture](https://github.com/anaregdesign/react-router-clean-architecture) for the Web UI. Package the Server and static UI together. Ship Worker as an independent image.

[FJ-04 and FJ-05](commands.md#fj-04--apply-once-and-resume) govern every delivery. ACK requires durable success of every mandatory effect. A lost claim reply grants no permission to send.

### Runtime configuration

- Supply runtime tuning parameters exclusively through the process environment. Invoke Flint with **no arguments**. Reject any argument after the executable, including an empty string, before reading configuration. Abort startup before opening listeners or contacting dependencies on any configuration error. Diagnostics must omit argument and environment values.
- Require `FLINT_NAMESPACE` once at startup. Its value must match `^[a-z][a-z0-9-]{0,52}$` exactly. Reject empty, padded or malformed values. Use that name for Flashlight and Whistle. Reject Push for another Namespace before executing any job.
- On Server require both `FLINT_SESSION_IDLE_TIMEOUT` and `FLINT_SESSION_MAX_LIFETIME` at startup. Each is a positive Go duration with an optional leading `+` and one or more unsigned integer components in `h`, `m` or `s`. Reject missing, empty, malformed, zero or overflowing values. Supply the resulting whole seconds to the [browser session policy](#browser-flow) without defaults, clamping or reordering.
- Changed limits apply to new sessions. To enforce shorter limits immediately, invalidate existing Flint sessions before putting the new policy into service.
- Keep protocol and authentication requirements fixed. Runtime tuning cannot change the public subject type, disable PKCE or bypass required passkey checks for registration and protected edits. All replicas of one issuer must enforce the same limits. See [configuration](configuration.md) for examples.
