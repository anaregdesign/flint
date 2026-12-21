# Carabiner access

[Flint #70](https://github.com/anaregdesign/flint/issues/70) replaces the
two product origins at `123c765`. The [Worker contract](worker.md) governs
each job. The [configuration reference](configuration.md) lists file names.

## Glossary

| ID | Term | Meaning | FLINT-CAR |
| --- | --- | --- | --- |
| C01 | Carabiner origin | One HTTPS scheme, host and optional port shared by both product clients. | 01, 02 |
| C02 | Document identity | URI SAN on the verified Flashlight client certificate. | 01, 02 |
| C03 | publisher identity | URI SAN on the verified Whistle client certificate. | 01 |
| C04 | Push lane | One incoming Worker route with its own bearer credential or exclusive authenticated ingress. | 01, 03 |
| C05 | Keyspace | Dedicated Hitch storage namespace for one application and product. | 02 |
| C06 | deployment history | Existing issuer generation that binds durable jobs and receipts. | 02, 03 |

## Contract

**FLINT-CAR-01** Every role uses the same Carabiner origin and private CA.
Reject a missing or malformed origin, any legacy product URL or CA setting,
and a missing database. Use TLS 1.3 or later. Each outgoing certificate
must have one valid URI SAN. Authorize the Document identity only for the
issuer database. Give the Worker a distinct publisher identity authorized
only to publish and look up the five configured topics. Keep each Push lane
independent. Require five distinct bearer credentials unless an exclusive
ingress authenticates requests.

**FLINT-CAR-02** Register a dedicated Keyspace per product. Scope the
Document identity to one application. All Document callers on a Flashlight
Runtime share its databases. Use a separate Runtime and Hitch credentials
for other grants. Restarting Carabiner at the same Carabiner origin must
preserve the deployment history, account data and pending work.

**FLINT-CAR-03** Check both successful and rejected settings. Compare
each configuration with the Lean model. Verify the product SDKs and each
Push lane. Reopen the existing deployment history after restart and verify
committed changes through another replica.
