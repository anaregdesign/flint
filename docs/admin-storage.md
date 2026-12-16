# Administrator inventory and delivery controls

This contract extends [Flashlight persistence](external-specification.md#flashlight-persistence-contract) for [Issue #23](https://github.com/anaregdesign/flint/issues/23). It covers a single issuer and database history. A list or metric is for inspection. Every administrative action independently reads and guards the authoritative records.

## Bounded discovery

1. Verify a live administrator session and the current account, epoch and role. Carry the deployment marker and all authorization dependencies in the same transaction as the selected records. A cursor alone confers no access.
2. Discover account, session and mail candidates with Flashlight v0.9.0 `List` in opaque document ID order, using an explicitly empty field mask. Restrict the candidate set by key family. Use `Query` on the existing `by_audit_expiry` index for audit, ordered by descending expiry millisecond and ID for ties. Freeze the range bound across that walk and check the exact retained deadline again on each page. A retention change may alter the relation between expiry order and event time.
3. Reread candidate keys from primary storage and decrypt their records. Check embedded identity bindings. Include the observed version or observed absence of each read in the final guarded decision. Apply exact filters in Flint. Publish a page only after successful validation. Discard results on a stale version, failed authentication, unreadable data, expiry or uncertain validation.
4. Authenticate and encrypt the continuation with a separate key derived from the issuer's private key material. Bind it to the issuer, history, viewing administrator, session digest, view and normalized filters including page size. Reject tampering, cross-view or cross-history reuse. Never expose raw backend tokens or credentials. A fresh request without a cursor starts over.
5. Use at most eight backend discovery calls per requested page. Default to 20 candidates and accept limits 1–20, with zero denoting the default. Limit each dashboard step to ten candidates because each session can require one additional owner check. A per-account session page reads at most one owner in addition to twenty candidates. Reserve up to nine more keys for the enclosing authorization and transaction. Enforce the [remaining byte and transaction limits](external-specification.md#atomic-changes) independently.

A filtered page can be short or empty. Continue while a cursor is present, including after an empty page. Deletion markers and shard boundaries can reduce the number of IDs returned. A complete traversal can require many requests, particularly for sparse filters. It is a rolling observation across pages. Concurrent writes can change which rows are observed. Never use a completed walk to decide who can sign in or whether an administrator can be removed.

## Read models

| View | Conditions and fields |
| --- | --- |
| Accounts | Include active and suspended accounts only. Optional status and administrator filters are conjunctive. Return account ID, current verified email, status and administrator flag. |
| Sessions | Require one account ID. Match the exact session document digest, stored owner, current history and epoch of an active account. Check authentication time ≤ last activity ≤ now, then require now strictly before both stored deadlines. Return the session digest, authentication time, last activity, earlier deadline and whether this is the viewing session. Inspecting a session never refreshes the target's activity. |
| Audit | Apply optional actor, target and action filters conjunctively. Return only retained events with actor, target, action, outcome and event time. |
| Mail | Show pending items of the current history before their delivery deadline, including leased items. Return an opaque message ID, purpose, attempts, scheduled next attempt, deadline and last-attempt failure state. Omit addresses, bodies, links and SMTP diagnostics. |
| Dashboard | Accumulate active and suspended account counts, active sessions under the same session checks, pending mail and pending last-attempt failures. Report the maximum positive delay since a pending item's scheduled next attempt in whole seconds, or zero when none is overdue. Each continuation carries cumulative counts. Mark them partial until the cursor is empty. |

No plaintext email address, bearer value, passkey material or role filter is added to an index. The account list discloses a verified address only to the authorized administrator. Do not put result rows, filter values, links or cursors in logs. Consent inventory uses the guarded effective client registry and per-client records described in [client administration](client-administration.md).

## Mail delivery and retry

- Keep the original recipient, purpose, [language](localization.md), token, history and deadline. Existing queued messages without language metadata use English. A lease advances the retry schedule and attempt count in a guarded transaction. The worker checks the account and any associated link and its purpose, owner, account revision, history and deadline before delivery.
- Report each SMTP attempt's success or failure to the local process counters without addresses or diagnostic text. Successful delivery removes the matching leased version. A failed attempt records failure only if the exact lease still belongs to that worker. Release that lease and preserve its scheduled retry. A stale worker cannot overwrite a new attempt. Process counters can reset on restart. The shared queue view reflects current persisted state.
- A manual retry requires a fresh single-use administrative proof, an unleased failed message of this history, a live deadline and still-valid delivery bindings. Atomically move its next attempt to now, clear the failure flag, consume the proof and record the audit event and receipt. Reject a second manual retry until another delivery failure. The worker still revalidates the message. Rescheduling does not issue another link, extend any deadline or guarantee successful delivery.
- A worker crash or lost acknowledgment can cause a repeat delivery. Link redemption remains single-use. A revoked or expired link cannot be reactivated by a retry.

## Upgrade and restore

Flashlight v0.9.0 has an immutable index catalog. The existing [two synchronous indexes](flashlight.md#provision-an-issuer) suffice. Retain the original Keyspace, data key and issuer. No reindexing or plaintext projection is required.

1. Stop traffic and fence legacy writers, including old workers. Before enabling bootstrap, reconcile an existing installation's administrator history independently. Deleted-only evidence cannot be reconstructed from tombstones. If a prior installation has lost all enrolled administrators, keep it offline and recover a verified administrator through the independent operator procedure before upgrade.
2. After binding the deployment, check the persistent `admin-state` marker. Only when absent, enumerate the stable account population in bounded pages. Count active administrators. Set `Initialized` if any active or suspended administrator exists. Pending signups do not count. Protect the creation with an absence check and the current deployment version. A concurrent initializer must accept only a confirmed marker. An interrupted census cannot publish a partial count.
3. Require the marker before allowing role or status transitions. Keep it permanently, update it atomically with those transitions, and never infer bootstrap permission from an empty page or a zero active count. On a [restore](external-specification.md#failures-and-restore), reconcile the marker alongside all post-cut role changes and invalidate old continuations before admitting requests.
