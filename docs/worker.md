# Stateless replicas and Push delivery

This is part of the [external specification](external-specification.md) for
[Issue #58](https://github.com/anaregdesign/flint/issues/58). The transport
contract is [Whistle Go SDK v0.10.0](https://github.com/anaregdesign/whistle/releases/tag/sdks/go/v0.10.0).
The issuer's authoritative state lives in Flashlight.

## Roles and deployment

Use three peer Go modules. Server and Worker each depend on Core. Neither
depends on the other. Ship separate images. Core supplies identity rules,
guarded changes, the encrypted Store, shared settings validation and OIDC
policy and signing. The Server owns Web and issuer HTTP routes. Only the
Worker implements Whistle requests, SMTP and delivery to relying parties.
Use the Remote SDKs through the [Carabiner origin](carabiner.md).
Use a dedicated mTLS certificate for Publish and LookupPublish. The document
certificate must have a different URI SAN. Keep the Push authentication
policy independent. Keep Whistle bindings in the Worker and Hitch and Tarp
out of every module.

Once a request returns, every replica may disappear. Sessions, challenges,
limits, reservations, jobs, attempts, audit and recovery progress must
survive. Only immutable settings, connections, request-local values,
disposable telemetry and wake signals can be process-local. No response requires a subsequent
goroutine. Stopping all Servers must leave delivery and cleanup operational.
Stopping all Workers must leave expiry, deletion and revocation effective.

Run the no-argument initializer offline with writers fenced. Check the
issuer, history reservation and any required restore evidence. Transition
the deployment to initializing under its observed version before changing
the roster, registry or queue. Complete the census if absent, reconcile the
OIDC policy, then validate the current queue and reconcile restored jobs.
Reject jobs without a valid outbox state and history. Only the same
initialization may seal the ready marker. An interruption must leave the
issuer closed. Resume under the same target with traffic still fenced. For a
restore, invalidate prior ephemeral authority and notifications, reconcile
outstanding deletion obligations and require a new history. Never apply an
old version, cursor or delivery to the new history. Preserve permanent
reservations.

Server and Worker startup perform read-only validation of the existing
deployment, roster, policy, Namespace and indexes. Require the ready format
and matching history. Keep the deployment version in each guarded operation
and validate current policy dependencies in the same decision. A replaced
replica cannot resume work with a stale guard. A bootstrap on an empty
Namespace is an explicit operator action.

## Job and outbox

[Issue #67](https://github.com/anaregdesign/flint/issues/67) replaces the
Flint retry scheduler in #58. Use new storage and a clean topic set. Fence
old replicas and publishers. Reject old deployment markers and v1 job and
continuation messages. Do not convert a live queue or run mixed writers.

### D1 · One publication per unit of work

Create the encrypted mail, event, consent purge or terms purge row in the
same guarded Apply as the business decision. It is its own outbox. The
Server finishes at Flashlight, including operation receipt reconciliation.
A failed Publish cannot undo account creation or reveal whether signup
or recovery issued a link. Keep [atomic limits](external-specification.md#atomic-changes).

[Server hints, Worker startup and Whistle assignment or periodic ticks](wake.md)
prompt the Worker to query the expiry
index with a fixed exclusive cutoff. Read at most 100 candidates per page,
revalidate rows, and checkpoint the cursor and unvisited suffix under a
version guard. Continue even on an empty page with a token. Reject stale
writes, restart invalid cursors and leave failed work discoverable.
A flint.continue.v2 hint may accelerate another page. A late, duplicate or
missed Tick is safe. The checkpoint and business records govern progress.

Use a non-reused key, issuer/history scope, topic, step and immutable time
bounds to bind the flint.job.v2 reference and producer ID. Include no
account, address, token, subject, destination or body. Only a new chunk
of a multi-step operation can advance the step. Round the earliest release
up and finite expiry down to Unix milliseconds. Require a positive release
time and a nonempty interval. Only purge jobs have zero expiry. Reject a
release at the Unix epoch even for a purge.

Persist the initial submission time before Publish. After an ambiguous
result use LookupPublish with the same producer ID. Retry identical bytes
only on confirmed absence within the original seven-day window, allowing
a full four-second RPC budget strictly inside that window. Compare before
rounding. Equality at seven days minus four seconds or a clock rollback
to before the initial submission time latches lookup-only for this step. Restoring the clock
cannot reopen admission. A conflicting producer ID in a Publish or
LookupPublish reply puts the pending or lookup-only step in the
quarantined state. A temporary transport failure leaves it unresolved.
Unresolved work requires operator investigation. Bind acceptance by guarded
reply, LookupPublish, or a verified early Push for that publication.
Late replies cannot overwrite newer work, change a claim or resurrect a
removed job.
Once accepted, no periodic GetEvent, re-publication or local retry timer.
Reject a Push for another publication ID without changing the binding.
A quarantined step refuses even an otherwise valid Push.
Index notifications for expiry cleanup only. Remove accepted purge work
from the due index, retaining its primary row until progress or completion.

### D2 · Execute one Whistle attempt

Whistle owns scheduling, attempt budgets, backoff, delivery history, DLQ
and Redrive. It can retry any non-2xx. Only the original immutable message
can retry. Never create a new publication to bypass a transport decision.
Use an exclusive business deadline, even when broker time differs. Re-read
the account, link, registration and destination as applicable. A revoked
grant or a stale destination cannot authorize delivery. Some deletion
notifications can outlive an account.

For SMTP and RP calls, commit an execution claim before I/O. Scope it to the
exact job, history, step, publication and delivery attempt, with a fresh
version. Bound it by 30 seconds, the request work budget and business
expiry. Require at least five seconds to acquire a claim and strictly more
than five seconds to start I/O. Recheck time before sending and completing.
Record the greatest authenticated Whistle (cycle, attempt) with the claim,
even if the I/O budget later runs out. Require a strictly newer pair for
every subsequent claim, including after release or expiry. Only Whistle
allocates these values. An ingress must never schedule retries of its own.
Concurrent deliveries observing a live claim must fail retryably. Only
another authenticated Push for the same publication ID can replace an
expired claim under the current version and eligibility checks. A second
claim based on the old version cannot commit. There is no independent
recovery that could restart a dead letter.

- On confirmed success remove the matching job. A repeated Push after removal
  succeeds without sending. A stale history or completed step is a no-op.
- On a temporary failure release only the matching live claim. Preserve the
  publication, step, original release, link and deadline. Return 503 even
  after the failure is saved. Only Whistle schedules the next attempt.
- A definitive SMTP RCPT rejection (5xx) finishes delivery only after a
  guarded removal. In the same transaction record negative SMTP health
  unless a more recent observation is already present. Transport, relay
  configuration and ambiguous failures remain retryable.
- A live claim, premature attempt, unresolved storage outcome or stale
  completion cannot confirm success. Resolve ambiguous writes by exact
  operation receipt. A missing operation receipt is inconclusive. Never
  retry the external call in the same invocation. SMTP acceptance followed
  by a crash before commit can duplicate mail. Keep links single-use and
  RP jti stable across attempts.

### D3 · Progress and restore

Split event fan-out into at most 20 children and the remaining parent per
decision. Purge at most 20 items per guarded tombstone check. Commit the
cursor and next step together. Reject overflow. Invalidate authorization
at the original decision. Physical cleanup is independent. Never discard a
deletion obligation on DLQ or during restore. On an explicitly fenced restore,
change history, drop old notifications and preserve deletion progress under
new publication identities. Expired records may be collected only after
checking type, time and observed version. Collect receipts without generating
a new receipt.

### D4 · Routes and operations

Use one authenticated Push subscription per route and the same route name
in flint.NAME, flint.NAME.worker and /push/NAME. Routes are reconcile,
mail.auth (mail carrying a link token), mail.notification (other mail),
events and purge. Check the route against the durable job. Keep operator
authority outside the issuer and Worker. Show only the guarded business
inventory, broker references and SMTP observation in Admin. Use Whistle
for delivery history, pause, dead letters and authorized Redrive. No manual
Flint reschedule. Monitor and redrive unresolved purges. Do not Discard them.

## Push boundary

Check the route's bearer before decoding, or explicitly
require a private authenticated ingress that cannot be bypassed. Require
TLS outside trusted ingress or loopback. Validate bounded Protobuf JSON
(up to 512 KiB), envelope, transport identity, lane, Topic, Subscription,
kind and scope. Tick metadata cannot confer authority. Do not accept a
caller-supplied arbitrary deletion key. No public issuer endpoints or
Whistle operator credentials belong on the Worker.

Process at most one job or a bounded reconciliation batch. Limit the request
to 20 seconds and the earlier transport deadlines, reserving 250 ms for the
response. Bound external calls by the job, lease and request, leaving four
seconds for persistence and reconciliation. Refuse to start with one second
or less available for the external call. Keep the five-second RP limit. A
Push lease cannot be extended. Return 204 only for durable progress or a
verified no-op, excluding a live claim. Reject malformed or unauthorized
requests with 4xx. Retryable failure, early delivery and unresolved storage
decisions require a non-2xx response. Whistle manages all delivery retries.
Pause stops new reservations. Fence running attempts before maintenance.
Observe backlog, stale leases, errors and unresolved DLQs.

## Delivery and receipt glossary

These terms distinguish the decisions in [D1](#d1--one-publication-per-unit-of-work),
[D2](#d2--execute-one-whistle-attempt) and [guarded writes](external-specification.md#failures-and-restore).
The API names in the last column retain their exact spelling.

| ID | Term | Meaning | Contract and identifier |
| --- | --- | --- | --- |
| G01 | producer ID | Flint's stable key for one immutable admission request. | D1 · `Message.Id` |
| G02 | publication ID | Whistle's identifier for an accepted message, shared by all attempts. | D1, D2 · `Job.Publication` |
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
| G14 | Push | Authenticated Whistle HTTP request that can carry a delivery. | D1, D2 · `RunJob` |
| G15 | Publish | Submit an immutable message to Whistle under a producer ID. | D1 · `Publish` |
| G16 | LookupPublish | Query Whistle for an admission by topic and producer ID. | D1 · `LookupPublish` |
| G17 | Apply | Flashlight operation that checks all preconditions and writes the batch atomically. | D1, guarded writes · `Store.Apply` |
| G18 | business deadline | Exclusive upper bound on a job's lifetime in Flint. | D2 · `JobRef.Deadline` |
| G19 | unknown outcome | Missing evidence of whether a guarded write committed. | Guarded writes · `ErrUnknown` |
