# Archived event-driven Outbox reconciliation

This contract ended with v0.14.0. See [commands](commands.md) for v0.15.0.

[Issue #75](https://github.com/anaregdesign/flint/issues/75) extends
[Worker delivery](legacy-delivery.md#d1--one-publication-per-unit-of-work).
Business decisions, publication fences, claims and retries keep their
existing authority.

## Glossary

| ID | Term | Definition | Requirement | Evidence |
| --- | --- | --- | --- | --- |
| W01 | Outbox write | Final put of a mail, event, consent purge or terms purge row in a Server transaction. Checks and deletes do not count. | FL-WAKE-01 | `Tx.Commit` |
| W02 | confirmed commit | Successful guarded Apply or matching operation receipt after an unknown outcome. The response can still be late. | FL-WAKE-01 | `Tx.Commit` |
| W03 | wake | Empty disposable request to check due work. Carries no job reference, identity, delivery authority or progress acknowledgement. | FL-WAKE-01 | `Wake.offer` |
| W04 | assignment tick | Whistle notification for a newly held source assignment epoch of the reconciliation subscription. | FL-WAKE-02 | `codec.wake` |
| W05 | pending wake | One local bit for a single consumer. Repeated offers coalesce independently of the durable scan checkpoint. | FL-WAKE-02 | `Wake.take` |
| W06 | recovery tick | Periodic Whistle notification for missed events, expiry and deferred work. | FL-WAKE-02 | `codec.wake` |
| W07 | legacy total | Elapsed seconds from before the second fingerprint check to verification of all five distinct confirmations. | FL-WAKE-03 | `compose-smoke.sh` |

## FL-WAKE-01 · After commit

For a confirmed commit with an Outbox write, offer a wake to the Server
dispatcher before returning. Preserve the operation result, including the late-result rule.
Do not wait for space, network I/O, publication or delivery. No wake for
an unconfirmed result, read or unrelated change. Close no channel used
by an in-flight request.

Use one dispatcher and one pending wake per Server. Send one empty HTTPS
POST to the configured private Worker service at `/wake`, with a dedicated
bearer, trusted CA, no redirects and a one-second budget. The platform
selects the Worker. Do not log credentials or business data. A failure
drops that hint. Keep Whistle credentials off the Server.

## FL-WAKE-02 · Worker and recovery

After read-only admission, immediately offer a startup wake. Accept only
the exact empty POST with one valid wake bearer, even behind trusted Push
ingress. A 204 on this private route means the hint was accepted locally.
Process a wake with one consumer per Worker. Keep one pending wake while
busy, including while waiting for a concurrent scan. Cancel and join the
consumer before closing dependencies.

Serialize local and Push reconciliation pages per Worker. Limit a
local wake to eight pages and 20 seconds. Use the guarded fixed cutoff
and cursor. After resuming an older checkpoint on startup, a Server wake
or an assignment tick, request a fresh walk so intervening commits are
visible. A later event resumes any unfinished work.
End a failed local attempt without a busy retry. Preserve the
[Push response and continuation rules](legacy-delivery.md#push-boundary).
On the single-partition `flint.reconcile` Topic enable
`tick_on_assignment` with one Push subscription. Accept the canonical
Whistle assignment tick with a positive uint64 epoch in
`{"assignment_epoch":N}` and ID `whistle.tick.v1/assignment/N` in
addition to periodic ticks. Repeated epochs are harmless. Keep a
low-frequency recovery tick (30 seconds in Compose) for missed hints,
failed scans, deferred work and expiry. Do not poll the store between
events. Eventual discovery assumes a healthy Worker, available dependencies,
advancing time and a later successful scan.

## FL-WAKE-03 · Measurement

Queue five distinct confirmations with both workers stopped. Stop both
Servers, restart the RPC host and compare the pending fingerprint before
either Worker restarts. Record the legacy total including that check.
Record elapsed time from each Worker launch separately.
Observe all recipients without order bias, verify links and record the first
and fifth distinct confirmations. These samples include process startup,
mail transport and observation overhead. They impose no latency guarantee.
