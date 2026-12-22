# Private HTTP probes

[Issue #88](https://github.com/anaregdesign/flint/issues/88) applies to each Server and Worker replica.

## Glossary

| ID | Term | Meaning | Rule |
|---|---|---|---|
| PH1 | probe | An HTTP request for the status of one replica | HP-01 |
| PH2 | listener | A private TCP address reserved for probes | HP-01 |
| PH3 | liveness | The local process can respond independently of its dependencies | HP-02 |
| PH4 | readiness | The replica can accept work with current Namespace history and OIDC policy | HP-02 |
| PH5 | drain | Permanent stop of admission on shutdown | HP-02 |
| PH6 | check | A read of Namespace history followed by validation of OIDC policy | HP-03 |
| PH7 | cache | Most recent completed check result, valid for less than one second from completion | HP-03 |
| PH8 | deadline | Exclusive limit two seconds after starting the check | HP-03 |

## HP-01

Enable a separate listener using `FLINT_HEALTH_ADDR`. Omission disables it.
Keep this port outside the public issuer and Push ingress. No client credentials are required.
Only GET and HEAD on the exact paths `/livez` and `/readyz` are supported.
Other methods on those paths return 405 and `Allow: GET, HEAD`. Unknown paths return 404.
Return an empty body and `Cache-Control: no-store`, including on failure.
No credentials, status details, metrics or administration routes belong on this port.

## HP-02

Bind the application port after opening the replica. Before startup completes the listener can be unreachable.
While answering probes, liveness returns 204 even on dependency failure or during drain.
Readiness returns 204 only on a successful check outside drain. Otherwise return 503.
After shutdown the listener closes. Monitor Whistle and mail delivery independently.

## HP-03

Use one shared check per process and reuse the cache for both success and failure.
Caller cancellation leaves other waiters unaffected. Return 503 at the deadline even for late success.
A new check waits for the previous one to finish. Drain cancels any check and overrides the cache.
The check must honor cancellation. Join it before closing storage.

## HP-04

The [verification record](verification.md) links model claims and tests.
Deploy the new listener and probe configuration together on each replica.
Remove the previous paths from the application listener. Roll back both changes together.
No persisted state changes.
