# One Namespace per issuer deployment

[Issue #72](https://github.com/anaregdesign/flint/issues/72) · Target design · [Camp decision](https://github.com/anaregdesign/camp/issues/1) · [Naming examples](https://github.com/anaregdesign/camp/blob/937d008a51b0f63c72fc5014b4fa1bbfb50dc9b0/docs/specification.md#ns-02--same-naming-tests-in-each-repository) · [Carabiner hosting](https://github.com/anaregdesign/carabiner/issues/3)

When an operator chooses `flint`, every Flint role uses that Namespace for issuer data and delivery. The product SDKs reach one Carabiner origin. Flashlight resolves `flashlight.flint` and Whistle resolves `whistle.flint`. Each product owns the mapping. Flint never accepts a physical Keyspace from a user.

The [v0.10.0 contract](carabiner.md) at [1081fca](https://github.com/anaregdesign/flint/tree/1081fca6f778cdb4b6b52500d6925cc937b80efd) describes the prototype. The next design replaces database selection and application routing in FLINT-CAR-01 and FLINT-CAR-02. It starts with empty storage. No compatibility layer or data transfer is required.

## Glossary

Use [C01–C04 and C06](carabiner.md#glossary) for the origin, service identities, Push lanes and deployment history. The [Worker contract](worker.md) defines jobs and delivery decisions.

| ID | Term | Meaning | Used in |
| --- | --- | --- | --- |
| FTN01 | Namespace | Explicit logical name selected by the operator for one issuer deployment. | FLINT-NS-01 |
| FTN02 | Keyspace | Exact Hitch storage name derived by a product from its name and the Namespace. Replaces C05 in this design. | FLINT-NS-01 |
| FTN03 | issuer | One Flint authority with its own accounts, keys and jobs. | FLINT-NS-01 |
| FTN04 | initialization | One-time provisioning of empty destinations before starting a new issuer. | FLINT-NS-02 |
| FTN05 | Outbox | Pending jobs committed atomically with issuer state in Flashlight. | FLINT-NS-03 |

## FLINT-NS-01 · Select the logical name once

Require the same explicit Namespace for initialization, Server and Worker. Configure it at deployment. A request, client identity or sign-in domain cannot override it. Operators sharing a Hitch cluster must allocate distinct names to independent issuers. Two callers choosing the same product and Namespace would reach the same storage.

Each product derives `<product>.<namespace>`. Require an ASCII name matching `^[a-z][a-z0-9-]*$`. The full Keyspace may occupy at most 64 bytes. [Flashlight](https://github.com/anaregdesign/flashlight/issues/145) allows 53 Namespace bytes and [Whistle](https://github.com/anaregdesign/whistle/issues/47) allows 56. Flint uses the intersection.

- **Accept** · `flint`, `flint-dev` or exactly 53 copies of `a`. A hyphen never creates another level.
- **Reject** · Missing, empty, mixed-case, dotted or 54-byte names. Check for inconsistent role settings in deployment validation before starting work.

## FLINT-NS-02 · Provision empty storage

Delete `FLINT_FLASHLIGHT_DATABASE` and compatibility-only selectors, adapters, examples, fixtures and tests. Remove `CARABINER_ENVIRONMENT`, `CARABINER_APPLICATIONS` and application routing from the deployment. Keep only the matching product SDKs. Do not introduce an Environment or Application setting in Flint. OpenID Connect clients and user consent are unaffected.

Before initialization, provision exact Store grants and the Whistle messaging policy. Configure Gateway grants where applicable. Use the same Carabiner origin with distinct Document and publisher identities, authenticated Push lanes and the existing service permissions. Flint authorizes its users before product access. Do not add per-Namespace user roles, certificates or access lists.

- **Accept** · A clean deployment configures both products, initializes the issuer once and starts two replicas.
- **Reject** · Missing storage grants, an unconfigured destination, a shared Document and publisher identity or destructive reinitialization on restart.

## FLINT-NS-03 · Verify isolation and restart

- **Accept** · Start fresh issuers in `flint` and `preview`. Commit an account and its pending Outbox job in `flint`. Replace a Carabiner replica and restart the Worker. Verify the account, original job identity, publication and delivery progress. Reconcile an uncertain publication with `LookupPublish` under the same Namespace and producer ID using the [Worker rules](worker.md).
- **Reject** · An account read, publication lookup, Push or job completion in `preview` affects `flint`. A replica replacement cannot erase state or turn an uncertain publication into a new job.

## Verification boundary

The [current Lean model](../formal/Flint/Carabiner.lean) classifies a database input. Its [256 cases](verification.md) do not test Namespace selection. Replace that input, compare Go and Lean on the new validation cases and run the two-issuer check with the new SDKs. The configuration spelling and SDK signatures remain open. The operator must allocate names consistently across deployments.
