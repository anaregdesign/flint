# Stateless replicas and Push delivery

This is part of the [external specification](external-specification.md) for
[Issue #58](https://github.com/anaregdesign/flint/issues/58). The transport
contract is [Whistle v0.3.0](https://github.com/anaregdesign/whistle/blob/v0.3.0/docs/specification.md).
The issuer's authoritative state lives in Flashlight.

## Roles and deployment

Use three peer Go modules. Server and Worker each depend on Core. Neither
depends on the other. Ship separate images. Core supplies identity rules,
guarded changes, the encrypted Store, shared settings validation and OIDC
policy and signing. The Server owns Web and issuer HTTP routes. Only the
Worker implements Whistle requests, SMTP and delivery to relying parties.
Keep Whistle bindings in the Worker and Hitch and Tarp out of every module.

Once a request returns, every replica may disappear. Sessions, challenges,
limits, reservations, jobs, attempts, audit and recovery progress must
survive. Only immutable settings, connections, request-local values and
disposable telemetry can be process-local. No response requires a subsequent
goroutine. Stopping all Servers must leave delivery and cleanup operational.
Stopping all Workers must leave expiry, deletion and revocation effective.

Run the no-argument initializer offline with writers fenced. Check the issuer,
history reservation and any required restore evidence. Transition the
deployment to initializing under its observed version before changing the
roster, registry or queue. Complete the census if absent, reconcile the
OIDC policy, then validate the current queue and reconcile restored jobs. Reject jobs without a valid generation and history. Only the same initialization may seal
the ready marker. An interruption must leave the issuer closed. Resume
under the same target with traffic still fenced. For a restore, invalidate
prior ephemeral authority and notifications, reconcile outstanding deletion
obligations and require a new history. Never apply an old version, cursor or
delivery to the new history. Preserve permanent reservations.

Server and Worker startup perform read-only validation of the existing
deployment, roster, policy, database and indexes. Require the ready format
and matching history. Keep the deployment version in each guarded operation
and validate current policy dependencies in the same decision. A replaced
replica cannot resume work with a stale guard. A bootstrap on an empty
database is an explicit operator action.

## Job and outbox

In the same Apply as the business decision write the sealed mail, event,
consent purge or terms purge row. Each row is its own outbox. The Server
finishes at Flashlight, including receipt reconciliation. There is no call
to Whistle on an anonymous signup or recovery path. All [atomic limits](external-specification.md#atomic-changes)
apply to the expanded transaction. Split fan-out into at most 20 children
and the remaining parent per decision. Delete at most 20 consent or terms
entries per step with a guarded tombstone and saved progress. Never defer
the loss of authority to physical cleanup.

Bind immutable publication inputs to issuer, history, opaque key, kind and a
positive generation. Derive an ASCII producer ID within 64 characters. Use
a versioned reference with no address, token, subject, destination URL or
message body. Round earliest dispatch up and finite expiry down to Unix
milliseconds. Do not publish an empty interval. Use zero expiry for purges.
Keep exact business time in the sealed row. The existing expiry index
discovers the next check, independently of the business due time, lease
end and notification deadline. An expired message never authorizes sending.

1. A dedicated periodic Push discovers rows using a fixed exclusive cutoff
   and bounded pages of at most 100 candidates. Re-read the current primary
   row for each decision. Carry the continuation and any unvisited suffix
   across calls in a guarded, encrypted checkpoint. An empty page with a
   token continues the same walk. A failed item stays discoverable on
   another pass. Never roll a competing checkpoint backwards. After
   exhaustion begin a new walk with a fresh cutoff. Invalid continuations
   require a restart. A continuation Push is a latency hint. Missing,
   repeated or late ticks cannot authorize an effect.
2. Record the first submission time before sending. Confirm a publication
   ID only against the same unclaimed generation. An authenticated Push
   can win before that update. Never recreate removed work from a reply.
   Resolve an uncertain admission with LookupPublish. Only submit identical
   bytes within the original seven-day window on a trusted clock. At the
   boundary or on rollback before the first send, use lookup only. Require
   operator reconciliation for an unresolvable admission. GetEvent tracks
   accepted obligations. Never bypass an open DLQ by republishing. A replay
   of a producer key is not evidence of business completion.
3. A Worker may perform one external effect only after the exact Job,
   history, generation, eligibility, account/link or registration bindings,
   time and deployment were guarded and its unique lease was confirmed.
   Verify the same immutable reference for redrives. Keep the due time
   stable during the claim. A new lease ends at the earlier of claim plus
   30 seconds and the notification deadline. Use a fresh version and lease
   ID for each attempt. A signed notification retains its own jti across
   attempts. Account deletion notifications can validly outlive the account.
4. Check time immediately before sending and at completion. A live matching
   lease can complete once. Success releases the payload. Persist a failure
   and advance the generation with new due time equal to the claim time
   plus FLINT_RETRY_INTERVAL. Schedule the retry with not_before, including
   when the next periodic reconciliation repairs missing publication.
   After lease loss require the original transport's acknowledgement
   before advancing. A duplicate or operator redrive can acknowledge the
   persisted claim. Hold open DLQs, absent evidence and unresolved
   admissions for reconciliation. Quarantine mismatched producer IDs.
   Recovery uses the later of that due time and recovery.
   Do not dispatch again past the deadline. A manual retry requires the
   existing proof, failure, eligibility and audit guards. An attempted
   submission can only be advanced before its due time. At and after
   release keep transport recovery and DLQ disposition with Whistle,
   including on an uncertain publication. Advance the
   generation atomically. CancelScheduled is optional cleanup. A lost
   cancellation race cannot let an obsolete generation act.
5. Resolve uncertain Apply results by exact receipt within the request
   budget. An absent receipt is inconclusive. Never repeat an uncertain
   business change blindly. External effects can repeat after a lost
   result. Preserve single-use links and RP deduplication by issuer and jti.
   Report shared delivery outcomes separately from per-process metrics.
   Only explicitly disposable expired versions may be collected. Deleting
   an expired receipt must not create another receipt.

## Push boundary

Use one Push subscription per route. Paths are /push/ followed by reconcile,
mail, events or purge. The corresponding Topic is flint.NAME and Subscription
flint.NAME.worker. Check the route's bearer before decoding, or explicitly
require a private authenticated ingress that cannot be bypassed. Require
TLS outside trusted ingress or loopback. Validate bounded Protobuf JSON
(up to 512 KiB), envelope, transport identity, lane, Topic, Subscription,
kind and scope. Tick metadata cannot confer authority. Do not accept a
caller-supplied arbitrary deletion key. No public issuer endpoints or
Whistle operator credentials belong on the Worker.

Process at most one job or a bounded reconciliation batch. Limit the request
to 20 seconds and the earlier transport deadlines, reserving 250 ms for
the response. Bound external calls by the job, lease and request, leaving
four seconds for persistence and reconciliation. Refuse to start with
under one second available for the external call. Keep the five-second
RP limit. A Push lease cannot be extended. Return 204 only for durable
progress or a verified no-op, including an already guarded claim recoverable
on expiry. Reject malformed or unauthorized requests with 4xx. Retryable
failure, early delivery and unresolved storage decisions require a non-2xx
response. Whistle's transport retry and DLQ are separate from business
rescheduling. Pause stops new reservations. Fence running attempts before
maintenance. Observe backlog, stale leases, errors and unresolved DLQs.
