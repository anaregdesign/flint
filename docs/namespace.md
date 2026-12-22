# One Namespace per issuer deployment

[Issue #72](https://github.com/anaregdesign/flint/issues/72) · [Camp decision](https://github.com/anaregdesign/camp/issues/1) · [Naming examples](https://github.com/anaregdesign/camp/blob/v0.1.0/docs/specification.md#ns-02--same-naming-tests-in-each-repository) · [Carabiner hosting](https://github.com/anaregdesign/carabiner/issues/3)

When an operator chooses `flint`, every Flint role uses that Namespace for issuer data and delivery. The product SDKs reach one Carabiner origin. Flashlight resolves `flashlight.flint` and Whistle resolves `whistle.flint`. Each product owns the mapping. Flint never accepts a physical Keyspace from a user.

## Glossary

Use [C01–C04 and C06](carabiner.md#glossary) for the origin, service identities, Push lanes and deployment history. The [Worker contract](worker.md) defines jobs and delivery decisions.

| ID | Term | Meaning | Used in |
| --- | --- | --- | --- |
| FTN01 | Namespace | Explicit logical name selected by the operator for one issuer deployment. | FLINT-NS-01 |
| FTN02 | Keyspace | Exact Hitch storage name derived by a product from its name and the Namespace. See C05. | FLINT-NS-01 |
| FTN03 | issuer | One Flint authority with its own accounts, keys and jobs. | FLINT-NS-01 |
| FTN04 | initialization | One-time provisioning of empty destinations before starting a new issuer. | FLINT-NS-02 |
| FTN05 | publication | Immutable command accepted in the selected Whistle Namespace. | FLINT-NS-03 |

## FLINT-NS-01 · Select the logical name once

Require the same explicit Namespace for initialization, Server and Worker. Configure it at deployment. A request, client identity or sign-in domain cannot override it. Operators sharing a Hitch cluster must allocate distinct names to independent issuers. Two callers choosing the same product and Namespace would reach the same storage.

Each product derives `<product>.<namespace>`. Require an ASCII name matching `^[a-z][a-z0-9-]*$`. The full Keyspace may occupy at most 64 bytes. [Flashlight](https://github.com/anaregdesign/flashlight/issues/145) allows 53 Namespace bytes and [Whistle](https://github.com/anaregdesign/whistle/issues/47) allows 56. Flint uses the intersection.

- **Accept** · `flint`, `flint-dev` or exactly 53 copies of `a`. A hyphen never creates another level.
- **Reject** · Missing, empty, mixed-case, dotted or 54-byte names. Check for inconsistent role settings in deployment validation before starting work.

## FLINT-NS-02 · Provision empty storage

Use `FLINT_NAMESPACE` on every role. Keep only the matching product SDKs. OpenID Connect clients and user consent are unaffected.

Before initialization, provision exact Store grants and the Whistle messaging policy. Configure Gateway grants where applicable. Use the same Carabiner origin with distinct Document and publisher identities, authenticated Push lanes and the existing service permissions. Flint authorizes its users before product access. Do not add per-Namespace user roles, certificates or access lists.

- **Accept** · A clean deployment configures both products, initializes the issuer once and starts two replicas.
- **Reject** · Missing storage grants, an unconfigured destination, a shared Document and publisher identity or destructive reinitialization on restart.

## FLINT-NS-03 · Verify isolation and restart

- **Accept** · Start fresh issuers in `flint` and `preview`. Publish a command in `flint`. Check that no corresponding business write precedes delivery. Replace a Carabiner replica and restart the Worker. Verify the original job identity, publication and delivery progress. Reconcile an uncertain publication with `LookupPublish` under the same Namespace and producer ID using the [admission rules](commands.md).
- **Reject** · An account read, publication lookup, Push or job completion in `preview` affects `flint`. A replica replacement cannot erase state or turn an uncertain publication into a new job.

## Verification boundary

The [Lean model](../formal/Flint/Carabiner.lean) checks the name against both product limits. [640 comparisons](verification.md) exercise the Go loaders. The [live fixture](../scripts/flashlight-test.sh) uses the real SDKs on two replicas. The operator must allocate names consistently across deployments. The [Kubernetes test](../deploy/kubernetes/manifest.test.ts) compares the example settings across roles.
