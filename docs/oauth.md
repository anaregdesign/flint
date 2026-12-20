# Native sign-in, API access and logout

This section of the [external specification](external-specification.md) covers [Issue #56](https://github.com/anaregdesign/flint/issues/56). Start with the [Web sign-in flow](integration.md#sign-in-and-retrieve-claims) for a server-side service. Use the additional permissions below only for clients that need them. Keep service membership, authorization and local session cookies at the application.

## Registration

The [client registry](client-administration.md) accepts the following optional fields in a file entry or the editable registration. Omit an unused URI. Each URI must use HTTPS, an ASCII hostname and no user information or fragment. Use the exact callback format for logout redirects. Verify ownership of all destinations before approval.

| Field | Contract |
| --- | --- |
| `management_uri`, `support_uri` | Links for the user to manage membership or contact the service. The active connections view returns these when configured. |
| `events_uri`, `backchannel_logout_uri` | Endpoints for signed lifecycle notifications and logout requests respectively. The exchange records subscriptions. Delivery requires a current enabled registration and an unchanged destination for that subscription. |
| `post_logout_redirect_uris` | Array of exact destinations permitted after confirming logout. |
| `allow_refresh` | Boolean enabling requests for `offline_access`. Defaults to false. |
| `resource_client_id` | A single confidential client in this sector with the same owner. Enables requests for `api`. |
| `check_recovery` | Boolean permitting a confidential first-party client to check current recovery protection. Defaults to false. |

The file's `scope` string or administrator's `scopes` array lists ordinary scopes. The extension fields themselves enable `api` and `offline_access`. Always include `openid`. Reject repeated scopes. API and offline grants both require explicit confirmation on each new authorization, even if a previous connection exists. Silent requests needing approval return `consent_required` after the login check. The consent page shows the target client ID and offline request when present.

## Native applications

Register a separate public client with `token_endpoint_auth_method` set to `none`, no secret and no verification keys. Use a platform-claimed HTTPS callback in the system browser. Verify the OS association on each supported platform before admitting the client. Custom schemes, loopback HTTP, embedded browser sign-in and implicit flow are outside this profile. Never switch an existing client between public and confidential in place. Follow the [native application guidance](https://www.rfc-editor.org/rfc/rfc8252.html#section-7.2).

Generate fresh PKCE verifier, state and nonce for every attempt. Bind them to the pending login in app-private storage. Validate the exact callback, state and response before exchanging the code. POST `client_id` with the exact redirect URI, code and S256 verifier to `/token`, omitting Authorization and client assertions. Validate the ID token as in the Web flow. A public client can redeem its own grants and request their revocation. Only confidential clients can introspect.

## Two access token uses

1. Without `api`, the access token permits UserInfo under the existing claim and connection rules. An uploaded picture requires the same authorization at `/avatar`. No resource indicator is permitted.
2. With `api`, send the exact absolute `resource` indicator formed by the issuer plus `/resources/` and the registered resource client ID. This URI identifies the target and has no HTTP handler. The API token can only be validated by that audience at introspection. It cannot be used at UserInfo or the avatar endpoint. Do not request `email` or `profile` with `api`. Make a separate authorization for those claims. An absent, disabled or mismatched target is invalid. See [resource indicators](https://www.rfc-editor.org/rfc/rfc8707.html#section-2).

For example, register the confidential service `photos` first. Register `mobile` in the same sector with `resource_client_id` set to `photos` and `allow_refresh` set to true. For issuer `https://id.example`, request the following additional authorization parameters with the normal state, nonce, PKCE, client ID and callback.

```text
scope=openid%20api%20offline_access&resource=https%3A%2F%2Fid.example%2Fresources%2Fphotos
```

Reject unexpected resource indicators. A token request may omit scope and resource or repeat their exact authorized values. Grant changes require a new authorization. Access tokens are opaque. Cap expiry at the earlier of the configured access token deadline and the original login's absolute deadline, rounded down to whole seconds. Apply account epoch, deployment history, enabled client, sector, subject, connection generation and end-session checks on every use. Pin the originating client version for API grants and refresh families, plus the target version for API grants. A version change requires a new authorization.

## Refresh and replay

A successful code exchange returns a refresh token only for an approved `offline_access` request. The family comprises this token, its replacements and all associated access tokens. Use protected storage. POST `grant_type=refresh_token` and `refresh_token` to `/token` with the same registered client identity. Serialize refresh requests for each family. A successful refresh returns new access and refresh tokens and keeps the original authentication time, scopes, audience and absolute deadline. It provides no new ID token or evidence of recent user interaction.

Verify the current connection and consent generations and accepted terms before rotation. An offline grant can survive idle timeout or ordinary local sign-out. It expires at the original session's maximum lifetime even if a subsequent configuration would permit longer sessions. A confirmed end-session request, account revocation or disconnect also blocks renewal.

Each handle has one current position in a family. The first successful exchange commits the family, spent-code evidence, handles and connection together. A rotation atomically replaces its current handle and mints both fresh tokens. Retain hashed references to prior handles and code redemption through the family deadline. A matching code replay or authenticated presentation of an old refresh handle retires the entire family. In a race, the losing request can invalidate the winning response. Restart authorization on uncertain delivery. Never retry the same refresh token. See [OAuth security guidance](https://www.rfc-editor.org/rfc/rfc9700.html#section-4.14).

## Introspection and revocation

Send form-encoded POST requests to the discovered endpoints. Use a single [client authentication method](integration.md#client-authentication). For JWT authentication the sole audience is the exact endpoint being called. Client assertions are consumed once across endpoints.

- [Introspection](https://www.rfc-editor.org/rfc/rfc7662.html) at `/introspect` accepts `token`. Authenticate as the resource client for an API token or the original client for a UserInfo token. Return only `{"active":false}` for unknown, expired, revoked, refresh or wrong-audience tokens. An active response includes `active`, `iss`, `sub`, `aud` as a client ID string, `client_id` as the originating client, `scope`, `exp` and `token_type` equal to `Bearer`. Verify all expected bindings. Require `api` and the intended audience for API calls. Enforce service-specific permissions independently. Reject malformed, stale and unavailable evidence.
- For a UserInfo token with `check_recovery` approved at issuance and currently enabled on a first-party confidential client, include `recovery_locked`. This Boolean reports whether mailbox recovery is blocked. Never return roles, credential counts or key details. Require a fresh positive answer for actions conditioned on recovery protection. A missing value does not satisfy this condition.
- [Revocation](https://www.rfc-editor.org/rfc/rfc7009.html) at `/revoke` accepts `token` from the originating client. Revoke a known access token and retire its family if present. Revoking a known refresh handle also retires the family. Respond with empty HTTP 200 for success, unknown tokens and another client's tokens. Never disclose whether another client owns a token.

## Logout

A local application logout deletes local state. Ordinary Flint sign-out ends one issuer session. Neither action revokes existing grants by itself. To revoke a grant independently, use `/revoke`.

For [RP-initiated logout](https://openid.net/specs/openid-connect-rpinitiated-1_0.html), first clear the application's session. Navigate the same browser to `/end_session` with `client_id`, optionally `post_logout_redirect_uri` and fresh `state`. A signed Flint `id_token_hint` can identify the client instead. Validate a supplied hint against the published key, issuer, audience and current subject. The hint is only an identifier. A live browser session and explicit confirmation remain mandatory. Prefer GET with the client ID. A form-encoded POST also requires the session cookie.

Opening the prompt cannot sign out the user. Only a same-origin confirmation POST bound to that browser session, prompt, history, client version and deadline can consume it. End the session and invalidate its derived grants through the original absolute deadline. Leave other logins intact. Return state only to the exact registered destination, or return to the issuer home page without state if no redirect was requested. The application verifies state and avoids automatic login on its logout landing page.

Account-wide revocation and other subscribed security events can trigger [back-channel logout](https://openid.net/specs/openid-connect-backchannel-1_0.html). A form-encoded `logout_token` uses RS256, type `logout+jwt`, issuer, client audience, pairwise subject, issue and expiry times, unique `jti` and the standard logout event. No nonce or session identifier is present. Verify these fields and the signature, deduplicate by issuer and event ID, and end local sessions for the identified subject. This subject-wide signal is separate from the browser-specific prompt. Always keep [bounded revalidation](shared-issuer.md#revocation-deadline) enabled.

## Upgrade

Stop older writers and workers. A registry-v3 fingerprint fences older policy readers. Preserve unchanged file entries, managed clients, sector assignments and revocation counters. Existing issuer sessions keep their deadlines. Discard prior application sessions and pending authorizations. Earlier codes and access tokens lack the required originating-session binding and cannot be used. Upgrade browser, issuer and clients together. Never downgrade in place.
