# Administrator inventory and mail inspection

This contract extends [Flashlight persistence](external-specification.md#flashlight-persistence-contract) for [Issue #23](https://github.com/anaregdesign/flint/issues/23) and [Issue #82](https://github.com/anaregdesign/flint/issues/82). The [archived mail view](#archived-mail-projection) records the earlier Issue #67 contract. It covers a single issuer and Namespace history. A list or metric is for inspection. Every administrative action independently reads and guards the authoritative records.

## Bounded discovery

1. Verify a live administrator session and the current account, epoch and role. Carry the deployment marker and all authorization dependencies in the same transaction as the selected records. A cursor alone confers no access.
2. Discover account, session and legacy mail candidates with Flashlight `List` in opaque document ID order, using an explicitly empty field mask. Restrict the candidate set by key family. Use `Query` on the existing `by_audit_expiry` index for audit, ordered by descending expiry millisecond and ID for ties. Keep each walk and its continuation tokens within the selected Namespace and collection. Freeze the range bound across that walk and check the exact retained deadline again on each page. A retention change may alter the relation between expiry order and event time.
3. Reread candidate keys from primary storage and decrypt their records. Check embedded identity bindings. Include the observed version or observed absence of each read in the final guarded decision. Apply exact filters in Flint. Publish a page only after successful validation. Discard results on a stale version, failed authentication, unreadable data, expiry or uncertain validation.
4. Authenticate and encrypt the continuation with a separate key derived from the issuer's private key material. Bind it to the issuer, history, viewing administrator, session digest, view and normalized filters including page size. Reject tampering, cross-view or cross-history reuse. Never expose raw backend tokens or credentials. A fresh request without a cursor starts over.
5. Use at most eight backend discovery calls per requested page. Default to 20 candidates and accept limits 1–20, with zero denoting the default. Limit the legacy mail view and dashboard steps to seven candidates each. A legacy mail candidate can require three guarded reads for the message, account and link. Eight such candidates and nine enclosing keys could exceed 32 operations. A per-account session page reads at most one owner in addition to twenty candidates. Reserve up to nine more keys for the enclosing authorization and transaction. Enforce the [remaining byte and transaction limits](external-specification.md#atomic-changes) independently.

A filtered page can be short or empty. Continue while a cursor is present, including after an empty page. Deletion markers and shard boundaries can reduce the number of IDs returned. A complete traversal can require many requests, particularly for sparse filters. It is a rolling observation across pages. Concurrent writes can change which rows are observed. Never use a completed walk to decide who can sign in or whether an administrator can be removed.

## Read models

| View | Conditions and fields |
| --- | --- |
| Accounts | Include active and suspended accounts only. Optional status and administrator filters are conjunctive. Return account ID, current verified email, status and administrator flag. |
| Sessions | Require one account ID. Match the exact session document digest, stored owner, current history and epoch of an active account. Check authentication time ≤ last activity ≤ now, then require now strictly before both stored deadlines. Return the session digest, authentication time, last activity, earlier deadline and whether this is the viewing session. Inspecting a session never refreshes the target's activity. |
| Audit | Apply optional actor, target and action filters conjunctively. Return only retained events with actor, target, action, outcome and event time. |
| Mail | The [legacy Flashlight projection](#mail-inspection) has no matching rows in a clean command Namespace. |
| Dashboard | Accumulate active and suspended account counts and active sessions under the same session checks. Each continuation carries cumulative counts. Mark them partial until the cursor is empty. The legacy field `mail_pending` remains zero for commands. |

No plaintext email address, bearer value, passkey material or role filter is added to an index. The account list discloses a verified address only to the authorized administrator. Do not put result rows, filter values, links or cursors in logs. Consent inventory uses the guarded effective client registry and per-client records described in [client administration](client-administration.md).

## Mail inspection

From v0.15.0 the Server publishes each [command](commands.md) directly to Whistle. The message contains the mail instructions. Neither service writes a durable mail Outbox row in Flashlight. Worker operation results track guarded decisions and effect progress. They cannot be enumerated as pending mail.

The console still exposes **Pending mail** at `/admin/mail`. The `mail` view of `POST /api/admin/read` and the dashboard field `mail_pending` inspect only the earlier Flashlight records. A clean command Namespace returns no matching rows and a count of zero even while Whistle holds undelivered commands. The initializer rejects legacy job rows. Never use these views to confirm delivery, decide to resend or authorize a cutover.

Use [Whistle operations](operations.md#delivery-and-cleanup) for backlog, attempts, dead letters and Redrive. Check the original subscription even for a command with several effects. Only a separately authorized Whistle operator can intervene. Keep those credentials outside Flint and the browser. Flint provides no broker administration endpoint or manual retry action. Reject `retry-mail`. The system view reports the most recent persisted SMTP observation and its timestamp for this history, or unknown. It cannot identify a message or prove inbox delivery.

### Archived mail projection

[Issue #67, D4](https://github.com/anaregdesign/flint/issues/67) describes the [earlier delivery format](legacy-delivery.md). Its read-only projection remains covered by [AdminStorage.lean](../formal/Flint/AdminStorage.lean) and the [inventory tests](../core/identity/list_test.go).

- Given a stored message and job, require the current history, a live deadline, the eligible account and any valid link. Omit expired, superseded and revoked records. A guarded read never claims, reschedules or acknowledges work.
- Return only `purpose`, `topic` (`mail.auth` or `mail.notification`), `deadline` and `publication_state`. The states were `pending`, `lookup-only`, `quarantined` and `accepted`. Only an accepted record can supply its validated opaque `publication_id`. Keep recipients, contents, links, tokens, internal keys, credentials, attempt details and diagnostics private.
- The Lean theorems `mail_visibility`, `publication_evidence`, `mail_redaction` and `mail_examples` concern this projection of an existing mail record. `mail_budget_boundary` justifies the seven-candidate bound. These statements do not establish Whistle queue depth, command progress or SMTP delivery. The page, session and census results remain applicable to their respective Flashlight reads.

## Upgrade and restore

Flashlight uses an immutable index catalog per Namespace. Initialize the [two synchronous indexes](flashlight.md#provision-an-issuer) and [document TTL](operations.md#configure-carabiner) together on fresh storage. Follow the [cutover procedure](operations.md#deploy-the-public-identity-contract) for older installations. Preserve the Namespace, data key and issuer across replica replacements. Set `FLINT_NAMESPACE` to the logical name and register that same name on every replica. Verify the target before starting Flint. Never initialize a populated Keyspace. Follow the [deployment boundary](shared-issuer.md#deployment-boundary).

1. Stop traffic and fence existing writers, including workers. Before enabling bootstrap, reconcile an existing installation's administrator history independently. Deleted-only evidence cannot be reconstructed from tombstones. If a prior installation has lost all enrolled administrators, keep it offline and recover a verified administrator through the independent operator procedure before restore.
2. In the offline initializer after binding the deployment, check the persistent `admin-state` marker. Only when absent, enumerate the stable account population in bounded pages. Count active administrators. Set `Initialized` if any active or suspended administrator exists. Pending signups do not count. Protect the creation with an absence check and the current deployment version. A concurrent initializer must accept only a confirmed marker. An interrupted census cannot publish a partial count.
3. Require the marker before allowing role or status transitions. Keep it permanently, update it atomically with those transitions, and never infer bootstrap permission from an empty page or a zero active count. On a [restore](external-specification.md#failures-and-restore), reconcile the marker alongside all post-cut role changes and invalidate old continuations before admitting requests.
