# Stateless replicas and Push delivery

[Asynchronous operations](commands.md) define the contract for
[Issue #82](https://github.com/anaregdesign/flint/issues/82).
The supported transport is [Whistle Go SDK v0.11.0](https://github.com/anaregdesign/whistle/releases/tag/sdks/go/v0.11.0).

## Roles and deployment

Only Server can Publish. Only Worker consumes Push. Both depend on Core
and use the [Carabiner origin](carabiner.md) with their own identities.
Whistle knows its configured subscription, destination URL and
authentication policy. It has no knowledge of accounts, SMTP, Worker
instances or Flashlight. Carabiner adds no application behavior.
Searchlight has no role in admission, execution or settlement.

Use the offline initializer once with all writers fenced. Verify the
issuer, deployment marker, history, roster and OIDC settings before
admitting traffic. An interrupted setup leaves the issuer closed.
Replicas validate the marker on startup and guard each decision by the
same version. Neither process runs a wake dispatcher, assignment monitor,
timer loop or background delivery after a response.

## Command delivery

### D1 · One publication per unit of work

Choose one of four routes per command. Use purge for any cleanup,
otherwise prefer mail.auth for link delivery, then mail.notification for
other mail and events for lifecycle notifications. Keep public no-op
link requests on mail.auth. The Server uses its distinct mTLS publisher
identity for Publish and LookupPublish. Seal one message per attempt
sequence. See [FJ-03](commands.md#fj-03--admission-and-replay).

### D2 · Execute one Whistle attempt

Authenticate the request before decoding. Validate the Namespace,
subscription, Topic, producer ID, progress and envelope. The Worker
applies the guarded decision once and advances at most one successful
unit per Push. Check the current route digest before RP delivery. Guard
a claim before external I/O. When a recipient fails, rotate to other
unfinished recipients within the request budget. Limit a pass to 20
attempts. Release the claim and update any SMTP observation with the
guarded outcome. Only successful units advance the checkpoint.
An ambiguous confirmation can require another call after claim expiry.
Use stable event IDs and the same original link on retries.

### D3 · Progress and restore

Use the same publication for every page and every recipient. Compare
the Whistle checkpoint with the operation result even after completion.
A higher broker checkpoint blocks settlement. Keep unresolved failures
in Whistle for review. Before restoring, fence both services and publishers,
reconcile every applied change, notification and outstanding deletion
against independent evidence, and follow [FJ-06](commands.md#fj-06--quiescence-and-migration).
Old histories cannot be replayed into a new history. The initializer
does not migrate outstanding work. Leave the issuer offline if continuity
cannot be established.

### D4 · Routes and operations

Register `flint.NAME.worker` for `flint.NAME` targeting `/push/NAME`
for each route in D1. Enable Continue. Disable all periodic notifications
and assignment hints to the receiver. An idle service needs no requests.
See [configuration](configuration.md) and [operations](operations.md).

## Push boundary

Accept POST with a single JSON content type, the correct bearer or
private authenticated ingress, and Whistle delivery metadata. Accept only
`flint.command.v1` with source `flint` and type `application/octet-stream`
for its sealed data. Bound execution by the earliest of the incoming
request deadline, Whistle Push deadline and 20 seconds from entry,
reserving 250 ms for the response. Return 204 only after confirmed
completion. Return 409 with `Whistle-Continue` for durable forward
progress. Other failures remain non-2xx. [FJ-05](commands.md#fj-05--finish-or-continue)
defines settlement, timeout and Redrive.

## Delivery and receipt glossary

These terms distinguish the decisions in [D1](#d1--one-publication-per-unit-of-work),
[D2](#d2--execute-one-whistle-attempt) and [guarded writes](external-specification.md#failures-and-restore).
G03–07 and G18 describe the [archived job format](legacy-delivery.md).
See [CJ01–18](commands.md#glossary) for the command format and deadlines.

| ID | Term | Meaning | Contract and identifier |
| --- | --- | --- | --- |
| G01 | producer ID | Flint's stable key for one immutable admission request. | D1 · `Message.Id` |
| G02 | publication ID | Whistle's identifier for an accepted message, shared by all attempts. | D1, D2 · `Operation.Publication` |
| G03 | step | One unit of work within a job. Only bounded progress starts a new unit. | D1, D2 · `Job.Step` |
| G04 | release time | Earliest dispatch instant, rounded up to a positive Unix millisecond. | D1 · `Message.NotBefore` |
| G05 | expiry | End of validity. Round down to milliseconds for transport. Purges have no deadline. | D1, D2 · `Message.ExpiresAt` |
| G06 | lookup-only | Durable admission state that forbids further Publish calls for this step. | D1 · `PublishLookupOnly` |
| G07 | quarantined | Durable state that blocks admission and execution after contradictory evidence. | D1 · `PublishQuarantined` |
| G08 | attempt | Whistle delivery identified by its cycle and attempt number within the cycle. | D2 · `DeliveryPosition` |
| G09 | claim | Guarded, time-limited right to start one external call for an attempt. | D2 · `ExecutionClaim` |
| G10 | operation receipt | Digest stored atomically with a guarded write in Flashlight. | Guarded writes · `Tx.Commit` |
| G11 | precondition failure | Definite rejection of the current Apply before any mutation takes effect. | Guarded writes · `ErrConflict` |
| G12 | inconsistent evidence | The operation receipt contains a different digest. The write may have committed. | Guarded writes · `ErrUnavailable` |
| G13 | cycle | Whistle counter starting at zero. Redrive starts a new cycle. | D2 · `DeliveryPosition.Cycle` |
| G14 | Push | Authenticated Whistle HTTP request that can carry a delivery. | D1, D2 · `RunCommand` |
| G15 | Publish | Submit an immutable message to Whistle under a producer ID. | D1 · `Publish` |
| G16 | LookupPublish | Query Whistle for an admission by topic and producer ID. | D1 · `LookupPublish` |
| G17 | Apply | Flashlight operation that checks all preconditions and writes the batch atomically. | D1, guarded writes · `Store.Apply` |
| G18 | business deadline | Exclusive upper bound on a job's lifetime in Flint. | D2 · `JobRef.Deadline` |
| G19 | unknown outcome | Missing evidence of whether a guarded write committed. | Guarded writes · `ErrUnknown` |
