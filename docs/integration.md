# Connect a server-side Web application to Flint

Use an OIDC library with Authorization Code Flow and PKCE `S256`. For [local development](architecture.md#local-development-and-production), configure the issuer as `https://localhost:8443`. Trust the local certificate in both the browser and the Web application's server. Keep the client secret or client signing key on that server.

The [Go client](../core/client/client.go) and [TypeScript client](../sdk/typescript/index.ts) implement confidential server-side sign-in with `client_secret_basic`, `openid`, a query-free callback and live revalidation. See [native applications](oauth.md#native-applications) for the public client profile.

## Register a client

Administrators can [register clients in the Web UI](client-administration.md) after verifying ownership and approving the requested permissions. Each write requires a fresh passkey proof. Use an exact client ID and a stable owner label. For local development, register a single callback host without a sector manifest. The Web UI accepts manifests only from public HTTPS destinations.

Operators still set `FLINT_CLIENTS_FILE` and `FLINT_SIGNING_KEYS_FILE` to protected JSON files. The offline initializer validates both files before publishing their revisions. It revalidates them against the issuer's stored policy at startup. To start with no file registrations, use `{"revision":1,"clients":[]}`. Flint rejects command-line arguments.

A client file for a local blog can look like this. Replace the placeholder with the digest of a new, high-entropy secret. The [local fixture](../scripts/local.sh) generates a disposable secret and equivalent registration for testing consent.

```json
{
  "revision": 1,
  "clients": [
    {
      "client_id": "blog",
      "client_name": "Local blog",
      "redirect_uris": ["https://blog.localhost:8444/callback"],
      "sector_owner": "local",
      "scope": "openid email profile",
      "claims": ["email", "email_verified", "nickname"],
      "first_party": false,
      "enabled": true,
      "token_endpoint_auth_method": "client_secret_basic",
      "client_secret_sha256": "<base64url of SHA-256 of the secret>"
    }
  ]
}
```

- Use 1–128 ASCII letters, digits or `._~-` for identifiers and ownership labels. Choose the display name with care. It appears on the consent screen.
- Register exact HTTPS callback URLs with ASCII hosts. Use A-labels for internationalized domains. Do not include a fragment, user information, or preexisting `code`, `state`, `error` or `iss` parameters. Only `pairwise` subjects are supported. Omitting `subject_type` selects `pairwise`.
- The space-separated `scope` must include `openid`. Only `email` and `profile` may be added. List permitted [personal claims](external-specification.md#userinfo-disclosure) explicitly. Every client needs explicit consent for personal claims. Set `allow_refresh` or `resource_client_id` separately for optional [OAuth permissions](oauth.md#registration). The `first_party` flag never grants consent. Omitting `enabled` disables access.
- Set `sector_owner` to a stable operator-assigned label after verifying common administrative control. All clients in one sector must have the same owner. Without `sector_identifier_uri`, one client must use one callback host. Ports and paths do not create separate sectors.
- To share subjects across callback hosts, register the same approved HTTPS `sector_identifier_uri` on each client. Serve a JSON array containing every callback URL exactly, for example `["https://blog.localhost:8444/callback","https://social.localhost:8445/callback"]`. Flint checks the document on creation, edits and re-enablement. Requests have a five-second timeout, a 64 KiB size limit and no redirect following. A manifest's extra entries grant no redirect permissions. Only approve endpoints the operator trusts Flint to contact.

### Client authentication

Prefer `private_key_jwt`. Replace the two authentication fields in the blog example with these fields, using the client's actual public RSA modulus in unpadded base64url.

```json
{
  "token_endpoint_auth_method": "private_key_jwt",
  "jwks": {
    "keys": [
      {"kty":"RSA","kid":"blog-key","use":"sig","alg":"RS256","n":"<modulus>","e":"AQAB"}
    ]
  }
}
```

Send [a signed client assertion](https://openid.net/specs/openid-connect-core-1_0.html#ClientAuthentication) in `client_assertion` and `urn:ietf:params:oauth:client-assertion-type:jwt-bearer` in `client_assertion_type`. Sign with RS256 and name the registered `kid`. Set both `iss` and `sub` to the client ID. Use the exact endpoint URL being called as the sole `aud`, including for `/introspect` and `/revoke`. Generate a fresh `jti` for each request and set `exp` within the next five minutes. If supplied, `iat` and `nbf` must not be in the future. An accepted assertion is consumed even if grant validation fails.

For `client_secret_basic`, the Web UI shows a generated secret once, on creation, rotation or transition from JWT authentication. Transfer it directly to the application's secret store. If the response is lost, reload the inventory and rotate again. A rotation replaces the credential immediately.

For file registration, generate at least 32 random bytes and encode them as an unpadded base64url string. Give that string to the client. Set `client_secret_sha256` to the unpadded base64url SHA-256 digest of the **string**, without any trailing newline. Form-encode the client ID and secret separately before forming [HTTP Basic credentials](https://www.rfc-editor.org/rfc/rfc6749.html#section-2.3.1). Use one authentication method per request.

## Sign in and retrieve claims

1. Discover the endpoints at `/.well-known/openid-configuration` on the trusted issuer. Check that the returned `issuer` matches the configured URL exactly.
2. Start a browser navigation to `/authorize` with `response_type=code`, `client_id`, `redirect_uri`, `scope`, a fresh `state`, a fresh `nonce`, `code_challenge_method=S256` and `code_challenge`. Generate a fresh [PKCE verifier](https://www.rfc-editor.org/rfc/rfc7636.html#section-4.1) on the client server. Send the unpadded base64url SHA-256 digest of its ASCII bytes as the challenge. Keep the verifier, state and nonce in the application's pending transaction.
3. Check `state` on the callback before processing success or error. POST `application/x-www-form-urlencoded` to `/token` with client authentication, `grant_type=authorization_code`, `code`, the original `redirect_uri` and `code_verifier`. After a lost response, start a fresh flow. An authenticated replay of the same code with matching bindings revokes its live access token or refresh family.
4. Verify the ID token's RS256 signature against the published `/jwks`, plus the exact issuer, audience, expiry, nonce and any required authentication time. Use `(iss, sub)` as the application identity. The ID token has no profile or email claims.
5. Call `/userinfo` with the access token in the `Authorization: Bearer` header. Use GET or POST with no body. Require the exact `sub` from the ID token before accepting any claims. A missing profile, a reduced client approval or withdrawn consent can omit individual fields. With `openid` alone the response contains only `sub`.

Use `prompt=none` for silent access. Handle `login_required` or `consent_required` by starting an interactive request. Other supported prompts are `login`, `select_account` and `consent`. For `select_account`, the user chooses the account through a fresh passkey prompt. Canceling or failing that prompt leaves the previous session intact. `max_age=0` requires new authentication.

If users create an account during authorization, they can read the issuer’s terms before requesting the confirmation email and before registering a passkey. This grants no permissions to your application. A different browser can finish registration. Resume authorization in the original browser after sign-in.

### Profile claims after registration

The browser that completes first registration can supply a language tag and time zone. With the `profile` scope, approval for the relevant claims and any required consent, `locale` and `zoneinfo` may therefore appear in UserInfo before a user edits the profile. Either can be absent, changed or cleared. Preserve regional and script distinctions such as `pt-BR` and `zh-Hant`. A profile language can differ from the language of the issuer’s UI and email.

The `picture` claim can be a user-supplied HTTPS URL or, when that field is absent, the issuer’s `/avatar` endpoint for an uploaded image. Only send the UserInfo bearer to the exact trusted issuer endpoint. Never send it to an external URL or follow redirects. Flint’s generated icon and its seed stay private to the issuer. Grouping the language choices in the editor leaves existing profile values and client approvals intact.

## Application sessions

Register the blog and social network separately. Start with `scope=openid`. Use the [shared sign-in rules](shared-issuer.md) for local membership and permissions. Ask the person to choose their public name when joining. Keep role changes and local restrictions separate from authentication.

After validating the ID token, use the [Go example](../core/examples/relyingparty/session.go) as a reference for admission and revalidation. Keep the access token behind the application's own session cookie. Supply `Begin` with the configured issuer, validated principal and the earlier of the local deadline and a conservative access token deadline. Calculate the latter from the start of the exchange and `expires_in`, allowing for timestamp precision and clock uncertainty. Discard the session on logout, leave, expiry or failed validation.

Call `Authorize(ctx, false)` before a protected read and `Authorize(ctx, true)` on every write. Reads may reuse a successful check for less than 60 seconds from its **start**. Deny access on failure. Check local membership, CSRF and permissions for the operation separately. Use fresh authentication with `max_age=0` and verify `auth_time` and the original principal for privileged changes. For a new login create a new transaction and local session. Public reading can continue independently.

For a privileged action requiring protected recovery, register `check_recovery` on a confidential first-party client. Require current [introspection](oauth.md#introspection-and-revocation) with `recovery_locked: true` for this exact user and token. This decision cannot confer a local role.

Clear the local session on logout. For a coordinated browser logout, register the exact post-logout URI and navigate to [`/end_session`](oauth.md#logout) with the client ID, registered URI and fresh state. Keep the landing page signed out. The browser prompt affects grants for this login. Configure back-channel logout to receive subject-wide revocations.

On [upgrading to registry-v3](oauth.md#upgrade), restart pending flows and all local application sessions. On [upgrading from v0.5.1](connections.md#upgrade-from-v051), discard all previous application sessions and unversioned authority. The following historical registry migrations describe only registry changes to otherwise current grants.

## Change registrations and signing keys

Web changes take effect across replicas without a restart. Every change invalidates pending authorization flows and unspent codes for that client. **Disable** and **Revoke** also invalidate earlier UserInfo tokens permanently, including after re-enabling. Revoke leaves the client available for new sign-ins. Edits and secret rotation require reauthorization for API grants and refresh families. Standalone UserInfo grants remain subject to the current approval, the original grant and any required consent. Applications manage their own sessions separately.

Keep the original file row unchanged once an administrator manages that client in the Web UI, even for a single rotation or revocation. Make subsequent changes using the Web UI or [client automation](client-administration.md#optional-client-features). Leave Web-created clients out of the file. Flint stores the effective registrations in the issuer's encrypted policy and rejects file changes that would replace them.

Use independent increasing positive integer revisions for the two files. Keep every original registration in the client file. To disable a file-managed client, set `enabled` to `false` in its own revision. Keep the enabled flag unchanged when editing other registration fields. Re-enabling is a separate decision. The stored owner and sector are permanent, including on disabled clients. To move a client to another sector, register a new client ID and plan an explicit application migration.

For `FLINT_SIGNING_KEYS_FILE`, use a separate issuer key. Store one active PKCS #8 RSA private key as PEM and any other published keys as SubjectPublicKeyInfo public PEM. Encode newlines as `\n` inside JSON strings. Both issuer and client keys use RSA with exponent 65537 and a modulus of 2048–8192 bits.

```json
{
  "revision": 1,
  "active_kid": "issuer-1",
  "keys": [
    {"kid":"issuer-1","pem":"-----BEGIN PRIVATE KEY-----\n<PKCS #8 data>\n-----END PRIVATE KEY-----\n"}
  ]
}
```

For routine rotation, publish the next public key under a fresh `kid`. After clients can discover it, switch `active_kid` to that key, install its private PEM and replace the old private PEM with the matching public PEM. Keep the old public key through the last possible ID token expiry. Increment the signing revision at each step. Flint rejects early removal of the previous key, key ID reassignment and activation of retired keys.

Fence all writers and run `/flint-init` once with the new files before restarting replicas. A stale revision or different content at the same revision fails startup. A new revision fences old instances from OIDC decisions until they load the approved files. Use a new revision for a configuration rollback. Each file is limited to 1 MiB and the signing set to 16 keys. Keep changes within the [atomic operation budget](external-specification.md#atomic-changes). An initialization changing both files can write up to 28 client audit events in that batch.

### Upgrading the profile contract

Before v0.3.0, check for clients that depend on `preferred_username`. Remove that dependency and use the issuer and subject for identity. Follow the [rollout order](operations.md#upgrade-to-v030) and [legacy registration rules](client-administration.md#retiring-preferred_username). On an affected client a pending flow or code becomes invalid. Authorize again if needed. The server filters the retired claim from existing UserInfo grants.

### Upgrade from a file-only registry

Follow the [administrator upgrade procedure](admin-storage.md) and fence all legacy writers first. Run `/flint-init` offline with the existing files. A successful initialization tags the stored client fingerprint and records one migration audit event in a single guarded update. Running replicas that only understand the older fingerprint then fail their policy checks. Keep older binaries offline, including during a configuration rollback.

The old registry retained only the file revision of each client's last change. For disabled clients and clients last changed after revision 1, a previous disablement cannot be ruled out. Flint invalidates their pending flows, codes and UserInfo tokens once during upgrade. Applications can start a fresh authorization. Pairwise subjects and issuer sessions remain intact. Only current-format grants for enabled registrations unchanged since revision 1 survive this registry-only migration. The [v0.6.0 transition](operations.md#upgrade-to-v060) invalidates every earlier format.

## Verification

Run `go test -race ./oidc` from `core/` for the protocol and client administration tests. Run `scripts/flashlight-test.sh` from the repository root with local Docker for [the cross-replica test](../server/integration/oidc_test.go). It starts with a seeded authenticated session, then checks authorization, exchange, UserInfo, concurrent redemption, replay revocation, disablement, re-enablement and explicit revocation through separate Flashlight servers.
