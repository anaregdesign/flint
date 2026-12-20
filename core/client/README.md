# Flint for Go

Use the [SDK guide](../../docs/clients.md) to connect a confidential Web service. The [example application](../examples/relyingparty/) keeps membership and roles in its own store.

## Verify notifications

Read one compact JWT from the `application/secevent+jwt` body or the back-channel form's single `logout_token` field. Bound the request body before parsing. Use this pattern for the logout endpoint.

```go
event, err := client.VerifyEvent(ctx, raw)
if err != nil || event.Kind != flint.Logout {
    http.Error(w, "Invalid logout", http.StatusBadRequest)
    return
}
// Atomically record (event.Principal.Issuer, event.ID) and invalidate
// local sessions for event.Principal. A duplicate is a successful no-op.
```

Here `flint` names the Go client package. On a lifecycle endpoint, reject `flint.Logout` and handle only expected kinds. The verifier checks the signature, JWT type, issuer, client audience, subject, event ID, event name and times. Each delivery signature must be less than five minutes old. Retries carry the same event ID and a fresh signature. Acknowledge only after the local transaction commits. Keep [revalidation](../../docs/shared-issuer.md#revocation-deadline) active even when notifications are enabled.
