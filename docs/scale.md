# Delivery across replicas

[Issue 78](https://github.com/anaregdesign/flint/issues/78) extends
[the partition contract](subscribe-many.md) and [command delivery](commands.md).
Use the public Remote SDKs from Flint and independent disposable tooling
for Hitch administration.

## Glossary

| ID | Term | Meaning | Requirement |
| --- | --- | --- | --- |
| S01 | hot key | One immutable message ID repeated with the same message. | FLINT-SCALE-01 |
| S02 | hot partition | A partition with several distinct publications in the sample. | FLINT-SCALE-01 |
| S03 | confirmed operation | A publication matched to its exact offset, attempts and unique terminal action. | FLINT-SCALE-02 |
| S04 | assignment change | Observation of a new authorized owner and epoch on the intended position. | FLINT-SCALE-02 |
| S05 | restart interval | Time from before the second stopped fingerprint check through the fifth distinct confirmation. | FLINT-SCALE-03 |

## FLINT-SCALE-01 · Coverage

Compare one and two worker replicas with two event partitions and two
global slots. Run two replicas with nine partitions and three shared slots.
In the disposable nine-partition fixture, briefly suspend the isolated
Flint Worker during first admission. Require all three slots occupied,
never exceed that budget and resume the Worker before testing retries.
Record the actual assignment, active attempts, offsets and terminal action
for each partition. Report observed concurrency across replicas. Do not
infer a speedup. Keep one issuer Namespace and the normal Worker.

Repeat the hot key to verify deduplication. Send distinct IDs and reuse
a correlation ID. They can reach different partitions. A correlation ID
gives no ordering guarantee. Observe offsets and confirm order on a hot partition using distinct publications. Require coverage on every intended
partition and reject duplicate IDs, crossed identities or offset gaps.

## FLINT-SCALE-02 · Recovery

Use the disposable events route after an idle period. The normal Worker
rejects each synthetic Push without a business effect. Include a blocked
retry, replica addition, graceful replacement and abrupt loss. Capture
the assignment change, first reservation and settlement separately.
Require one confirmed operation per expected publication and record
redeliveries separately. Check the durable end, settled and acknowledgement
positions. Missing work fails even if totals match. Verify nine distinct
Store leaders using actual routing. Operator observations cannot trigger
work. Keep discovery and polling out of Flint.

## FLINT-SCALE-03 · Restart

Preserve the five-confirmation restart interval from Issue 76. Require the
same five pending IDs and publication IDs across the restart while both Servers
and both delivery processes are stopped. Measure both launches, the first
and fifth distinct confirmations and the original total using the same
monotonic clock. Reject stale fingerprints, missing or repeated confirmations,
crossed identities and a timeout at equality. Confirm every grant belongs to the intended recipient. Verify each link once and reject
replay. Report raw timings with image identifiers. Separate graceful shutdown
from lease recovery after abrupt loss. Never print message bodies, addresses,
links or credentials. Leave production defaults unchanged.
