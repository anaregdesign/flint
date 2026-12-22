# Asynchronous operations

[Flint #82](https://github.com/anaregdesign/flint/issues/82) governs the
Server and Worker from v0.15.0. Use a clean command history. See the
[Push boundary](worker.md) and the [verification record](verification.md#asynchronous-operations).
The deployment format rejects a mixed rollout.

## Glossary

Keep the [Namespace terms](namespace.md#glossary) FTN01–05 and the
[delivery terms](worker.md#delivery-and-receipt-glossary) G01–02, G08–17
and G19. A claim still protects a single external call. G03 and G06 do
not describe how a new command advances. Keep the separate clocks below.

| ID | Term | Meaning | Use |
| --- | --- | --- | --- |
| CJ01 | command | One immutable Whistle job for a whole business operation, including its required effects. | FJ-01–05, `Command.Job` |
| CJ02 | operation ID | Digest of issuer, history, actor scope and request key, fixed before Publish. | FJ-02–04, `Intent.operation` |
| CJ03 | intent | Authenticated operation ID, actor, history and canonical input including kind, target and expected version. | FJ-02–04, `CommandAdmission.Intent` |
| CJ04 | operation result | Guarded record of an application or rejection, bound to the exact intent and accepted publication. Distinct from the operation receipt for a single Apply. | FJ-02–06, `Result`, `State` |
| CJ05 | effect | One required external delivery or bounded cleanup unit. Identify by kind, destination and unit within the command. | FJ-04–05, `Job.required` |
| CJ06 | checkpoint | Count of distinct effect successes durably recorded for this publication. Unsigned 64-bit, initially zero. | FJ-05, `State.done` |
| CJ07 | Continue | Request another Push of the same publication after checkpoint progress. | FJ-05, `Reply.more` |
| CJ08 | ACK | Worker response requesting final success settlement by Whistle. | FJ-04–05, `Reply.ack` |
| CJ09 | application deadline | Exclusive last bound for starting the first guarded business decision. | FJ-02–04, `Job.deadline` |
| CJ10 | effect deadline | Independent exclusive limit on starting an external effect. A deletion obligation has no such limit. | FJ-04–05 |
| CJ11 | admission bound | Trusted lower bound, in seconds, on first possible broker acceptance. | FJ-03, `advice` |
| CJ12 | disclosure | Release of a secret to the original request after confirmation and a fresh authority check. | FJ-02, `disclose` |
| CJ13 | TTL | Storage policy permitting physical removal at or after an explicit deadline. | FJ-06, `ttl` |
| CJ14 | replay horizon | All times at which a command could be admitted again, delivered, redriven or restored. | FJ-03, FJ-06 |
| CJ15 | DLQ | Whistle's durable holding area for deliveries that exhausted their failure budget. | FJ-04–06 |
| CJ16 | Redrive | Authorized delivery of a held publication in a new cycle. | FJ-05–06 |
| CJ17 | request key | Client nonce supplied in `Idempotency-Key` or generated for one request. | FJ-02, `Request.Key` |
| CJ18 | result receipt | Digest binding one command to its publication for a scoped status query. | FJ-02, `Request.Receipt` |

## FJ-01 · One destination per Server request

Choose the route before the first persistent write. Include middleware,
rate counters, proof consumption, session touches, failure audits and
response handling in the request trace. Give a synchronous handler only a
Flashlight writer. Give a queued handler read-only Flashlight access and
the Whistle publisher. Check-only guarded reads are allowed. A request
that updates a counter and then publishes violates this rule in either
order. Worker execution has a separate boundary.

Preserve ingress protection before admission. Charge the business send
budget once in the Worker and guard the decision by operation ID.
A queue response can no longer promise a synchronous send-budget verdict.
Do not update session activity while admitting a command. Recheck authority
before applying it. Only the Worker performs asynchronous business work.

The following groups cover the current 13 mail purposes, nine RP event
kinds and two purge kinds. An RP is a relying party. Select the route by
operation and settings, even when the current subscriber set is empty.

| Server route | Operation | Worker obligations when applicable |
| --- | --- | --- |
| Synchronous | Token exchange, refresh, individual logout, reauthentication, first credential enrollment, profile and settings edits, sign-in with alerts disabled | None |
| Queued | Public signup or administrator invitation, mailbox recovery, request address change | Issue the corresponding link and send `signup`, `recovery` or `email` |
| Queued | Confirm address change or complete credential recovery | `changed` and `account.email_changed`, or `replaced` and `account.recovered` |
| Queued | Change keys, recovery protection or provider binding | `key-added`, `key-removed`, `recovery-locked`, `recovery-unlocked`, `external-linked` or `external-unlinked` |
| Queued | Sign-in with alerts enabled or replace recovery codes | `login` or `offline-codes` |
| Queued | Suspend, reinstate or delete an account | `account.suspended`, `account.reinstated` or `account.deleted`. Deletion also includes `purge` and any required `termspurge` |
| Queued | Open a deletion case, revoke all sessions, report a lost key, change a role, withdraw consent or disconnect | `account.deletion_requested`, `session.revoked`, `consent.withdrawn` or `connection.disconnected` |

Include every applicable obligation from the [lifecycle rules](platform.md#lifecycle-delivery).
For example, loss combines key removal with session revocation. Event
and Back-Channel Logout deliveries to one RP have different effect IDs.
Do not publish additional jobs for the same operation.

## FJ-02 · What the caller observes

| Status | Required evidence | Example |
| --- | --- | --- |
| `accepted` | Confirmed durable admission | HTTP 202 for a suspension request. The account may still be active. |
| `applied` | Matching operation result in the business Apply | Suspension, epoch advance, disabling owned clients and audit have committed together. RP delivery may remain. |
| `completed` | All mandatory successes and durable completion | Another Push can answer 204 without sending again, subject to the checkpoint check. |
| `rejected` | Durable refusal before application | A stale actor or target cannot authorize the change. |
| `unknown` | Missing, unreadable or mismatched evidence | No success, rollback or fresh submission inferred. |

Set a unique request key before sending a POST. Use 16–64 ASCII letters,
digits, underscores or hyphens. Reuse it only for the same intent. Without
a caller key the Server generates a fresh key for that request. Scope the
operation ID to the authenticated session, operator or public route class.
The same key can reach different Topics. One guarded operation result
prevents both commands from applying. Conflicting publications cannot
obtain one another's results.

For authenticated operations retain the returned `Idempotency-Key` and
`Flint-Operation-Receipt` together. Send both to POST `/api/operation`
with the same live session and browser origin, or `/operator/operation`
with operator authorization. A mismatched result receipt returns
`unknown`. Missing headers are invalid. An anonymous caller cannot
retrieve a result. The result receipt is distinct from G10 and grants no
authority. Never return a secret from either status endpoint.

Public link requests return 202 after confirmation. Other queued requests
may wait for Apply for at most ten seconds within the request deadline.
Use `Flint-Operation-Status` for the observed state. A timeout after
admission can return 202. A delayed external callback clears the provider binding and redirects to a pending page without issuing a session. A confirmed change can return its ordinary
success response while delivery remains pending. Revalidate a new
session or recovery codes immediately before disclosure. Revoking the
current session needs no secret in the response.

Prefer a matching result over an admission notice. A DLQ entry does not
undo an applied suspension. The [RP freshness bound](shared-issuer.md)
still applies after actual revocation. There is no revocation bound from
202. A broker outage can prevent admission. Monitor unapplied suspension
age separately from delivery backlog and isolate it from bulk cleanup.

Require current authority to view any result. Public signup and recovery
return the same response for eligible and ineligible addresses and expose
no account-specific status. For sign-in, provider linking and issuance
of one-time codes, bound the wait by the original request. Verify durable
application, the exact intent, original request and secret commitment,
current session and epoch, and the exclusive disclosure deadline. Reject
disclosure after a suspension, even with a valid earlier operation result.
Keep raw session and recovery-code values only in the original request.
On uncertain results withhold secrets and follow [fresh sign-in or
replacement](access-options.md#offline-recovery). Never repeat an external
authorization code exchange on redelivery.

## FJ-03 · Admission and replay

Directly Publish the complete fixed input, including authorization
references, version, language, deadlines and any single-use link value
needed after a crash. Bind authenticated encryption to the deployment
and purpose. Keep transport credentials and keys out of messages. Bound
the sealed input to the broker limit before admission. For recovery bind
the original owner and revision so a later owner cannot receive the link.
Read current eligibility in the Worker. Do not trust an arbitrary URL.
The encrypted command contains versioned checks, puts and deletes, rate
policies and an ordered plan of effects. Cap the sealed data at 262144
bytes. Allow at most 30 business keys including charges, reserving one
key each for the operation result and G10. Reject a command exceeding
the limit before Publish. Set the application deadline to the earliest
authorization bound or 24 hours after preparation, whichever comes first.

Fix the producer ID, Topic and immutable bytes for the attempt. Reusing
an operation ID with different input is a conflict. LookupPublish reports
admission by ID only. Never use an ID hit alone as proof of matching
bytes. The model's `exactBytes` requires independently established byte
identity. A new stateless replica that cannot establish this must withhold
exact acceptance, even if it can locate the original submission. Never
re-encrypt a request and claim identical bytes.

On an ambiguous Publish, look up the same identity. Retry only on
confirmed absence with identical bytes and a known admission bound.
Require the entire RPC budget strictly within seven days of the bound.
Stop on clock rollback, collision, unknown bound or equality at the end.
The model uses mathematical seconds. Implementations must compare at
full precision and check overflow. The seven-day broker window does not
limit the replay horizon. Retain the operation result and its identity
through that horizon, indefinitely while it is unbounded.

## FJ-04 · Apply once and resume

A valid Push must bind the issuer history, operation ID, intent and
publication ID. Read the operation result first. On first execution
recheck the live actor, role, proof, account, subscription versions and
application deadline immediately before submission. A check at submission
does not establish a commit-time clock predicate. Preserve all
[guarded identity changes](external-specification.md#atomic-changes).
Consume proof, update the account and audit, and create the operation
result under an absence guard in one Apply. Fit the operation receipt
and all guards in the existing budgets. Fail closed on uncertain writes
and reconcile using the matching receipt. A competing winner must be
read and matched before reuse.

Persist the exact obligation set or reproducible boundaries before losing
access to subscriptions or address ownership. Reject duplicate effect
IDs. A guarded confirmation records each successful unit once. A deletion
page commits its cursor with the corresponding changes. Keep the claim
and version checks of [D2](worker.md#d2--execute-one-whistle-attempt).
Revalidate the effect deadline and destination before sending. An
applied command skips its consumed proof on recovery. Never roll back
the change to retry an effect. A successful SMTP call followed by a
crash can cause duplicate mail. Reuse the same single-use link.

A policy-defined no-op has no required effects. Do not turn a required
delivery failure into a no-op. A final rejection cannot reapply. Return
non-2xx for failures, blocked work and unconfirmed changes. Preserve
unresolved mandatory work for DLQ intervention. The operation result
cannot act as a queue or a source of new Publish calls.

## FJ-05 · Finish or continue

Use [Whistle #58](https://github.com/anaregdesign/whistle/issues/58) on
enabled Push subscriptions. Authenticate the active delivery before
processing. Match its publication and compare the broker checkpoint
from `Whistle-Progress` with durable progress.

* If the broker is ahead, refuse even a local completion and investigate
  restore or corruption. If equal, resume unfinished work.
* After durable completion request ACK with HTTP 204. Every timely 2xx, including
  202, can settle the job. Never use it to request more time.
* With unfinished work and a strictly higher durable checkpoint, return
  HTTP 409 and one `Whistle-Continue` decimal header with that value.
  Replay it if the earlier response was lost. With no progress or an
  unresolved failure use ordinary failure handling. Never fabricate an
  increment. An unsupported sender can charge a failure for 409.
* Compare cycle and attempt lexicographically. For enabled Push allow
  attempts through the configured sum of continuation and failure limits,
  at most 65,567. Use the pair directly. The former rank with a stride
  of 32 aliases cycle 0 attempt 33 and cycle 1 attempt 1. Redrive retains
  application progress.

One inaccessible RP cannot stop progress on other ready recipients.
Keep the same command through retries and cleanup. Do not set the broker
expiry to the application deadline. For deletion use no message expiry
and deny discard while obligations remain. A shorter transport lifetime
could silently terminate deletion after the first page.

## FJ-06 · Quiescence and migration

Worker dispatch requires an authenticated Push. No Tick, startup scan,
assignment wake, resident subscription, poller or post-response dispatch.
Use zero minimum instances for both services. Flashlight, Whistle and
Searchlight remain independent. Carabiner hosts services only.

Check logical expiry at use. For [Flashlight #151](https://github.com/anaregdesign/flashlight/issues/151),
opt in only the disposable versions below. Clear selection when a pending
account activates or a case reopens. Store the exact application deadline
separately. Round a positive disposal time **up** to microseconds, reject
overflow and omit selection if no valid disposal time exists. Never copy
the old millisecond discovery index or reconciliation timestamp into TTL.

| Current cleanup families | Earliest permitted reclamation |
| --- | --- |
| `account`, `case` | Expired pending accounts or closed cases after retention only |
| `assertion`, `challenge`, `external-flow`, `flow`, `grant`, `link`, `proof`, `recovery-window` | Exact end of use, including any required replay protection |
| `code`, `end`, `ended`, `family`, `refresh`, `session`, `spent`, `token` | After all dependent authorization and replay deadlines |
| `audit`, `rate`, `receipt` | After retention, cooldown or reconciliation respectively |

Exclude permanent reservations, tombstones, open obligations and every
replayable operation result. A storage cleanup pass cannot authorize any
operation. Before cutover, fence old writers, inventory existing Outbox,
in-flight publications, deletion work and held deliveries. Reconcile each
with the old generation. Retire the old discovery path only after proving
coverage. Keep consumers for any accepted format until drained, including
during rollback. Fence stale histories after restore. Test subscriber
timeouts including cold start, release of credentials, ingress limits,
restore, idle requests and scale to zero before deployment.
