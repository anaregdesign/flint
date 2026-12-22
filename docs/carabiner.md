# Carabiner access

[Flint #72](https://github.com/anaregdesign/flint/issues/72) governs the
[Namespace](namespace.md) for both product clients. [Flint #82](https://github.com/anaregdesign/flint/issues/82)
governs the [Server and Worker roles](commands.md). The
[configuration reference](configuration.md) lists file names.

## Glossary

| ID | Term | Meaning | FLINT-CAR |
| --- | --- | --- | --- |
| C01 | Carabiner origin | One HTTPS scheme, host and optional port shared by both product clients. | 01, 02 |
| C02 | Document identity | URI SAN on the verified Flashlight client certificate. | 01, 02 |
| C03 | publisher identity | URI SAN on the verified Whistle client certificate. | 01 |
| C04 | Push lane | One incoming Worker route with its own bearer credential or exclusive authenticated ingress. | 01, 03 |
| C05 | Keyspace | Exact Hitch storage name derived by one product for the selected Namespace. | 02 |
| C06 | deployment history | Issuer generation that binds durable jobs and receipts. | 02, 03 |

## Contract

**FLINT-CAR-01** Every role uses the same Carabiner origin, private CA
and explicit Namespace. Reject a missing or malformed origin or Namespace.
Use TLS 1.3 or later. Each outgoing certificate must have one valid URI SAN.
Authorize the Document identity for Flashlight. Give only the Server a
distinct publisher identity authorized only to publish and look up jobs
on the four configured topics. The Worker requires only the
Document identity for outgoing product access.
Keep each incoming Push lane independent.
Require four distinct bearer credentials unless an exclusive ingress
authenticates requests. Keep Push credentials on the Worker and Whistle.

**FLINT-CAR-02** Register a dedicated Keyspace per product and Namespace.
All callers with the Document identity share access to registered Namespaces.
Flint must authorize requests before product access. Reject a Push for another
Namespace before job execution. Restarting Carabiner at the same Carabiner origin
must preserve the deployment history, account data and pending work.

**FLINT-CAR-03** Check both successful and rejected settings. Compare
each Server and Worker configuration with the Lean model. Verify the
product SDKs and each Push lane. Reopen the existing deployment history
after restart and verify committed changes through another replica.
