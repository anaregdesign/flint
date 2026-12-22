# Relying party SDKs

Use a confidential Web registration with `client_secret_basic`, `openid` and an exact query-free HTTPS callback. These adapters run in the service backend. For a native application or an API audience see the [OAuth guide](oauth.md). Choose a separate client for each service and deployment.

| Operation | Go | TypeScript on Node.js 22 or newer |
| --- | --- | --- |
| Install | `go get github.com/anaregdesign/flint/core/client@v0.16.0` | `npm install https://github.com/anaregdesign/flint/releases/download/v0.16.0/anaregdesign-flint-0.16.0.tgz` |
| Discover pinned issuer | `client.New(ctx, issuer, id, secret, callback, nil)` | `await discover(issuer, id, secret, callback)` from `@anaregdesign/flint` |
| Start login | `redirect, pending := c.Start(false)` | `const pending = await c.start()` then use `pending.url` |
| Verify callback | `s, err := pending.Complete(ctx, callbackURL)` | `const s = await pending.complete(callbackURL)` |
| Look up authenticated principal | `p, ok := s.Authorize(ctx, write)` | `const p = await s.authorize(write)` |
| Require protected recovery | `c.RequireProtection(ctx, s)` | `await s.requireProtection()` |
| Verify a signed lifecycle or logout event | `c.VerifyEvent(ctx, raw)` | `await c.verifyEvent(raw)` |
| End local session | `s.Close()` | `s.close()` |
| Start coordinated logout | `c.LogoutURL(redirect, state)` | `c.logout(redirect, state)` |

1. Keep secrets, transactions and sessions server-side. Bind an unpredictable handle to the initiating browser using a secure, HttpOnly, SameSite=Lax cookie. Route a callback to the instance holding the transaction. Remove it on first use or after ten minutes. Use a trusted callback origin and the actual response query. Reject any failure. Keep sensitive values out of logs.
2. Rotate the local handle on login. Enforce local idle and maximum deadlines. Store the principal by exact issuer and subject. The SDK checks UserInfo before admitting a session, on every write and after at most 60 seconds for reads. Restart authorization on expiry or denial. The adapters use short-lived UserInfo tokens. For a sensitive action start again with `true` and compare both principal fields to the current session. Recovery checks also need the [first-party option](oauth.md#registration).
3. Wrap handlers with Go `client.Protect` or TypeScript `protect` and a server-side session lookup. Reserve GET and HEAD for reads. Enforce application membership, CSRF and resource permissions in the application. Clear the local session and cookie on logout. Use an allowlisted post-logout destination and verify a fresh, browser-bound state on return.

## Linking an existing member

Require a fresh local login, explicit confirmation and CSRF validation. Use the authenticated local ID. Never search for a matching email. Bind the pending operation to this same local session. In the callback reload the authenticated local ID from that session.

```go
redirect, pending, err := c.StartLink(localID)
// Check err, store pending and redirect. On the one-use callback:
err = pending.Complete(ctx, callbackURL, currentLocalID, insertUniqueLink)
```

```ts
const pending = await c.startLink(localID);
// Save pending, then redirect to pending.url. On the one-use callback:
await pending.complete(callbackURL, currentLocalID, insertUniqueLink);
```

The SDK requests fresh Flint authentication and checks the current local ID before calling your insert function with the local ID and principal (plus context in Go). In one local transaction recheck the active member and insert a new binding with uniqueness constraints on both local account and issuer/subject within the service. Return an error on conflict. Never overwrite a link, grant a role, or merge content automatically. Unlinking requires a separate authenticated service action and an alternative means of local access.

## Receiving notifications

Read one bounded compact JWT as the lifecycle request body or from the logout form’s single `logout_token`. Verify it, require the correct kind for that endpoint (`logout` only on the logout endpoint), and atomically deduplicate by issuer and event ID when applying the local change. The SDK accepts signatures issued within five minutes. TypeScript timestamps are Unix seconds. See [delivery and reconciliation](platform.md#lifecycle-delivery).
