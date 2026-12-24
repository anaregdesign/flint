# Verifying the Flint specification

Run these commands from the checkout with Elan and Git installed. The project pins Lean 4.37.0 and uses Lean's standard libraries only.

```sh
cd formal
lake build
lake env lean -DwarningAsError=true Verify.lean
lake env leanchecker -v Flint
```

The [CI workflow](../.github/workflows/verify.yml) runs these checks for pull requests and pushes to main. The second command audits the imported modules and theorem dependencies, resolves the theorem references below and checks the reviewed Git blob IDs of the [external specification](external-specification.md) and all reviewed normative sections. The third command replays each Flint module's compiled declarations in the Lean kernel using its imports.

When changing the contract, first try to reproduce the ambiguous or conflicting case in the model. Check both successful and rejected paths. Review the model, examples and table together, then update the ID in [Verify.lean](../formal/Verify.lean) with `git hash-object ../docs/external-specification.md` from `formal/`. Run `lake clean` and repeat the checks above. A matching hash records the reviewed text. Neither the hash nor kernel replay can establish that a natural-language requirement was translated correctly.

## What the proofs cover

Names in the tables are relative to the `Flint` namespace. Theorems quantify over their stated inputs. Rows marked “Examples” use concrete values to check that acceptable paths exist and representative invalid inputs are rejected.

### Private HTTP probes

[HP-01 through HP-04](health.md) cover both standalone processes. Run `scripts/check-probes.sh` after building Lean. Each role compares 60 cases with its private HTTP handler. The model assumes the input represents the current Namespace and policy check. Timeout, concurrency and recovery use Go tests. Production network isolation requires separate validation.

| Obligation | Lean theorems |
| --- | --- |
| HP-01. GET and HEAD agree. | `Probes.same_head` |
| HP-02. Liveness ignores storage and drain. Readiness requires success outside drain. | `Probes.live`, `Probes.ready`, `Probes.drain_overrides` |
| HP-03. Drain is permanent, checks cannot overlap and a cached result expires at one second. | `Probes.no_overlap`, `Probes.expiry`, `Probes.drain_sticky` |

### Asynchronous operations

[Flint #82](https://github.com/anaregdesign/flint/issues/82) ·
[Contract](commands.md) · [Server](../formal/Flint/CommandAdmission.lean) ·
[Worker](../formal/Flint/Command.lean). The production binaries select command mode.
Only the archived Core comparisons below exercise Outbox and wake.
The old attempt rank is excluded from this path. The audit checks the
statements of the single-destination, disclosure, TTL, at-most-once,
ACK and Continue theorems as well as their names and dependencies.

| Obligation | Lean theorems |
| --- | --- |
| FJ-01. An admissible request containing Publish has no other persistent destination. Reject hidden middleware writes. | `CommandAdmission.single_destination`, `CommandAdmission.middleware` |
| FJ-02. Disclosure requires a live original request, exact evidence and time strictly before the bound. Results take precedence over acceptance. | `CommandAdmission.disclosure_iff`, `CommandAdmission.status_precedence`, `CommandAdmission.suspended_before_reply` |
| FJ-03. Resubmission requires an exact message and confirmed absence inside the time budget. Include collision, uncertainty and equality. | `CommandAdmission.resend_iff`, `CommandAdmission.publish_boundary` |
| FJ-04. Fresh authorized application with distinct obligations. Guarded result creation fences another first writer. The invariant holds across arbitrary traces. | `Command.apply_iff`, `Command.concurrent_first_write`, `Command.preserve`, `Command.trace`, `Command.at_most_once`, `Command.refusal` |
| FJ-04. Durable successes have matching confirmation events and persist. A successful ACK requires one application and evidence for each required effect. | `Command.evidence`, `Command.progress_persists`, `Command.ack_iff`, `Command.ack_requires_success`, `Command.finish_iff` |
| FJ-05. Exact checkpoint, lost response, rollback and restart. | `Command.continuation_iff`, `Command.repeat_checkpoint`, `Command.rollback_fence`, `Command.resumption` |
| FJ-05. Fencing beyond 32 attempts, previous rank collision and numeric bounds. | `Command.stale_cycle`, `Command.rank_collision`, `Command.attempt_bound`, `Command.extended_boundary` |
| FJ-06. Only an authenticated Push dispatches work in the trigger model. No early rounding or TTL for replayable and protected records. | `CommandAdmission.quiet`, `CommandAdmission.cold_start`, `CommandAdmission.no_early_delete`, `CommandAdmission.retained`, `CommandAdmission.rounding` |

**Assumed.** The adapter supplies complete write traces, truthful clock,
identity and eligibility observations, an injective effect inventory,
durable confirmations and an authenticated current lease. The trace is
for one bound publication in one uninterrupted history. Preserve its
result throughout replay. A lost reply does not erase a committed write.
The first-writer proof uses the existing Apply projection. A progress
confirmation represents a separate durable decision after external I/O.
The admission clock uses seconds, the TTL conversion uses nonnegative
nanoseconds and the other clocks are ordered samples in one unit.

**Tested in Core.** Run `scripts/check-commands.sh` after `lake build`.
`CommandOracle.lean` generates 96 first-application and replay cases
for `TestCommandOracle` (FJ-04/05) and 175 family and rounding vectors
for `TestDisposalOracle` (FJ-06). FJ-01–03 have independent regressions
in `TestCommandAdmission`, `TestCommandSuspendedBeforeReply`,
`TestCommandRevokeAll` and `TestCommandEnvelope`. FJ-04/05 also cover
eight competing suspension deliveries, an ambiguous Apply, a lost ACK,
stale versions, expired claims, independent recipients and paged deletion
in `core/identity/command*_test.go`. The deployment format fence prevents
a legacy replica from opening a command history and vice versa.

**Tested across modules.** Run `scripts/check-delivery.sh` and
`scripts/check-carabiner.sh` after building Lean with `GOWORK=off`.
The first script also runs the command comparisons above. In addition
to the 271 Core cases, `TestResendOracle` compares the Server's three-second
RPC budget against 32 decisions from `CommandAdmission.advice`.
`TestPublishLookup` checks encrypted byte reuse, ID-only hits and collisions.
`TestOnlyPublisherWrites` rejects a hidden Server write, including when the
Publish response is lost. `TestOperationReceipt` checks conflicting intent,
publication and authority. `TestOperatorSuspendCommand` holds the actual Worker decision behind an HTTPS request, verifies the previous epoch before Apply and checks lost ACK replay. `TestPushAcrossColdStarts` exercises an unchanged
publication through 33 continuations and a final ACK.
`TestManagedIngress` and `TestWorkerRoutes` exercise listener and route
restrictions. Two configuration loaders each consume the same 640
[Carabiner cases](#carabiner-access--carabinerlean).

The [live fixture](../scripts/flashlight-test.sh) with
`scripts/local.sh scripts/compose-smoke.sh` checks five unapplied
business changes against their durable Whistle publications across
a restart, delivers with both Servers stopped and checks Flashlight TTL
with both Flint Servers and the Flint Worker stopped. The RPC-only
fixture adds `TestCarabinerServeRetainsExpiredDocument` while its
TTL worker is stopped, then `TestTTLWorkerRemovesOnlyEligibleDocument` after
restart. Both passed against candidate `6e72b3c` and public Carabiner v0.8.0
source `5814e364cd7b682cf870660d8d1b96fbcf40ded1`. The public-image repetitions
passed at Flint `1646e9b0ff86d68a286fac1a0d530b2a835956d0` using the explicit
Flashlight v0.23.0 initializer override. After pinning the public image and
enabling its worker together, both default commands passed at Flint
`0c00359450d1c87fd22c9770e313f1552037103e` with the legacy v0.22.0 initializer
unchanged. No live test was skipped. The Namespace checks included publication
lookup before and after restart; both Compose runs completed delivery, recovery,
eligible-only cleanup and the offline checkpoint. These are disposable local
fixtures, not retained-storage migration or deployment qualification. Follow the
[qualification runbook](../deploy/compose/README.md#rpc-only-carabiner-qualification).
A 1×2 run exposed unequal offline checkpoints after successful delivery.
Stopping Flint alone cannot fence TTL cleanup.
`TestCheckpointInterval` inserts a short-lived record, requires its
removal and checks the expiry index through a fixed upper bound. Both
full reads must finish strictly inside that interval and agree. A
mismatch fails the run. It exercises one-use links, rejection,
retries, Redrive and disposal of synthetic invalid messages. Run
`scripts/scale-smoke.sh` for the separate 1×2, 2×2 and 2×9 matrices.

**Detection checks for #82.** Local negative controls changed one rule
at a time. The Lean audit rejected 11 edits to admission, disclosure,
expiry, trigger, retry, progress and settlement rules. Isolated Go
overlays changed TTL rounding, allowed operation reclamation, enabled
early ACK, accepted an equal checkpoint, permitted retry at equality,
ignored a receipt mismatch, bypassed final disclosure checks or accepted
progress after rollback. Each edit failed its corresponding regression
or oracle test. These controls test detection, not model completeness.

**Unverified.** These finite comparisons do not prove all handlers
equivalent to Lean. Validate a deployment's ingress, cold-start budget,
zero idle instances on Cloud Run, continuity after independent storage
restore and reconciliation of any prior work before cutover.
The deployment fence rejects old formats. No automatic in-place
migration is provided. Eventual delivery, bounded latency and
duplicate-free SMTP are outside the safety proof.

### [Public identity](external-specification.md#public-identity) · [Identity.lean](../formal/Flint/Identity.lean)

| Obligation | Lean theorems |
| --- | --- |
| Only admitted registrations with a nonempty redirect list and the public subject type | `Identity.registration_policy`, `Identity.unsupported_rejected` |
| Edits preserve disabled state. Authorization requires an exact redirect on an enabled registration | `Identity.edit_preserves_enabled`, `Identity.disabled_binding`, `Identity.exact_redirect` |
| Changes to a registration leave other clients and issuers unchanged. Allocations preserve both indexes of other issuers | `Identity.registry_isolation`, `Identity.allocation_isolation` |
| Examples of disabled edits, exact redirects and independent registrations and allocations | `Identity.Scenarios.registration_edits`, `Identity.Scenarios.independent_issuers` |
| The binding ledger starts consistent. Successful allocation writes both directions, preserves existing entries and maintains the invariant over arbitrary histories | `Identity.empty_invariant`, `Identity.allocate_writes`, `Identity.allocate_invariant`, `Identity.allocate_stable`, `Identity.history_invariant`, `Identity.history_stable` |
| Nonempty ASCII under the length bound, unique owner, no rebinding or reuse even for a newly registered account | `Identity.subject_format`, `Identity.unique_binding`, `Identity.binding_pinned`, `Identity.reuse_rejected`, `Identity.fresh_account` |
| Lookup checks both reservations. Every authorized client at an issuer sees the same subject for the same account across changes to registrations and allocation history. Issuers remain distinct | `Identity.lookup_iff`, `Identity.public_subject`, `Identity.issuer_separation`, `Identity.userInfo_exact` |
| Examples of a common subject across three clients, multi-host redirects, invalid registrations, collisions and case-sensitive comparison | `Identity.Scenarios.common_identity`, `Identity.Scenarios.registration_examples`, `Identity.Scenarios.collisions`, `Identity.Scenarios.exact_case` |

### [Accounts](external-specification.md#account-lifecycle) · [Account.lean](../formal/Flint/Account.lean)

| Obligation | Lean theorems |
| --- | --- |
| Activation requires the verified email and first credential. Ordinary edits need reauthentication | `Account.pending_gate`, `Account.activation_requires_both`, `Account.edits_require_reauth` |
| Ordinary account steps between role changes preserve the ID. Those finite runs preserve role, nondecreasing epoch and the live-account key invariant | `Account.step_id`, `Account.run_invariants` |
| Recovery requires an active account and role-specific proof. Retired keys remain unusable throughout any successful trace respecting reservations | `Account.recovery_policy`, `Account.retired_key_unusable`, `Account.recovery_keys_stay_retired` |
| Examples of attempted credential reuse following removal or replacement | `Account.retired_examples` |
| No administrator mailbox recovery, suspended recovery or transition out of deletion | `Account.admin_rejects_mail`, `Account.suspended_cannot_recover`, `Account.deleted_terminal` |
| Replacement changes the authorized key set. Old authority stays invalid after epoch advancement | `Account.recovery_revokes`, `Account.revoked_stays_revoked`, `Account.suspension_revokes`, `Account.deletion_revokes` |
| Examples of regular and administrator lifecycles and rejected edits | `Account.signup_recovery`, `Account.admin_lifecycle`, `Account.rejected_examples` |

### [Minimum user data](external-specification.md#minimum-user-data) · [UserData.lean](../formal/Flint/UserData.lean)

| Obligation | Lean theorems |
| --- | --- |
| Signup without a profile, sparse updates, empty string as removal and removal of the final value | `UserData.activation_minimum`, `UserData.sparse_iff_empty`, `UserData.edit_exact`, `UserData.empty_clears`, `UserData.clear_last` |
| Only locale and time zone may be initialized at successful activation. Recovery preserves the profile | `UserData.browser_fields`, `UserData.guarded_initialization`, `UserData.recovery_preserves` |
| The retired account projection retains only its ID. An initial profile write and a concurrent deletion prepared against the same empty profile cannot both commit | `UserData.deletion_minimum`, `UserData.deletion_race` |
| Extra claims require current authority, granted scopes, client approval and current consent. Omit missing fields and all extra claims for openid alone | `UserData.current_authority`, `UserData.disclosure_requires_grant`, `UserData.absent_omitted`, `UserData.openid_only` |
| Examples of both independent writes being possible, consent withdrawal, and separate email and profile permissions | `UserData.retirement_example`, `UserData.profile_example`, `UserData.email_example` |

### [Runtime configuration](external-specification.md#runtime-configuration) · [Startup.lean](../formal/Flint/Startup.lean)

| Obligation | Lean theorems |
| --- | --- |
| Any argument prevents startup. Both limits must be present, positive and representable in whole seconds. Successful loading preserves both values and requires the exact Namespace name | `Startup.arguments_rejected`, `Startup.load_iff` |
| A missing or invalid Namespace name prevents startup. Examples include an absent variable, a raw Keyspace, empty and padded names, non-ASCII input and the length boundary | `Startup.invalid_namespace`, `Startup.missing_namespace`, `Startup.namespace_examples` |
| Examples at the last whole second and the first overflowing second | `Startup.duration_boundaries` |
| Reuse respects both deadlines from the session's issuing environment | `Startup.reuse_within_environment` |

### [Authentication](external-specification.md#authentication-and-disclosure) · [Session.lean](../formal/Flint/Session.lean) and [Flow.lean](../formal/Flint/Flow.lean)

| Obligation | Lean theorems |
| --- | --- |
| [Passkey login](external-specification.md#passkey-sign-in) requests discovery, requires a verified registered key and binds the session to an active account and its current epoch | `Login.discoverable`, `Login.no_assertion`, `Login.confirmed` |
| Rejection preserves the previous session. A successful assertion selects its own account | `Login.rejected_keeps_session`, `Login.account_selection` |
| Silent requests never interact. Reuse implies approved scopes and claims, required consent, freshness and prompt compliance | `Session.silent_no_ui`, `Session.reuse_policy`, `Session.reuse_deadlines`, `Session.reauthentication_blocks_reuse` |
| Successful activity preserves the authentication time and original limits. At and after either deadline a stored session cannot be extended or reused | `Session.activity_preserves`, `Session.expired_stays_expired` |
| Reuse requires supported scopes and a matching scope for each personal claim. Examples include a client approved for an unsupported scope | `Session.reuse_scoped`, `Session.scope_examples` |
| With a sufficient retention deadline, routine rotation preserves a live token's verification key | `Session.rotation_keeps_live_key` |
| Stable ID token and UserInfo subjects. Wrong history or revoked accounts block session and UserInfo reuse, including after reinstatement | `Flow.userInfo_consistent`, `Flow.blocked`, `Flow.revoked_sso` |

### [UserInfo authorization](external-specification.md#userinfo-disclosure) · [UserInfo.lean](../formal/Flint/UserInfo.lean)

| Obligation | Lean theorems |
| --- | --- |
| Subject delivery requires the live token, exact issuer, enabled client, current account authority and matching ledger entry. A missing connection blocks silent reuse and all disclosures. All clients see the same subject across successful reads. Replay revocation blocks all claims | `UserInfo.subject_authority`, `UserInfo.unconnected`, `UserInfo.common_subject`, `UserInfo.replay_blocks_userInfo` |
| Session and UserInfo agree on claim scopes. All personal claims require current consent for the exact issuer, account, client and generation. Other records have no effect | `UserInfo.claim_mapping`, `UserInfo.exact_consent`, `UserInfo.other_consents_irrelevant` |
| A session cannot be reused with `preferred_username` in the resolved request. No UserInfo claim can have the retired name, even under an invalid grant | `Session.retired_claim_excluded`, `UserInfo.retired_name_excluded` |
| Examples of withdrawal, reapproval, disconnect and zero generation grant rejection and successful disclosure followed by replay revocation | `UserInfo.Scenarios.changed_policy`, `UserInfo.Scenarios.exchange_then_replay` |
| Examples with independent grants, withdrawal, disabled or missing client, wrong issuer, damaged ledger, case mismatch, expiry and stale history | `UserInfo.Scenarios.independent_client_permissions`, `UserInfo.Scenarios.invalid_contexts` |

### [Flashlight and single-use grants](external-specification.md#flashlight-persistence-contract) · [Apply.lean](../formal/Flint/Apply.lean) and [Exchange.lean](../formal/Flint/Exchange.lean)

| Obligation | Lean theorems |
| --- | --- |
| A successful guarded batch satisfies all preconditions and has the specified per-key effects. Stale, malformed or oversized batches reject | `Apply.committed`, `Apply.effect`, `Apply.stale_rejects`, `Apply.invalid_shape`, `Apply.over_budget` |
| An unregistered Namespace yields neither an observation nor a commit. Only a registered Namespace can establish key absence. A successful batch guards and changes only the Namespace selected at startup | `Apply.unregistered`, `Apply.observed_absence`, `Apply.scoped_commit` |
| A single document body over 256 KiB rejects the whole batch | `Apply.document_limit` |
| Competing creation fails while a reservation is held. At most one successful delete in any finite schedule without reissuing that grant key | `Apply.single_reservation`, `Apply.at_most_once` |
| [Subject allocation](../formal/Flint/Allocation.lean) keeps both reservation indexes consistent with the ledger. Competing writes cannot take the same account or subject, even for different clients | `Allocation.reserved`, `Allocation.preserves_ledger`, `Allocation.competing_write_rejected` |
| Only a matching action, purpose, live deadline and history permit consumption. Grant deletion and receipt creation agree. No second use | `Exchange.authorized`, `Exchange.invalid_grant`, `Exchange.grant_and_receipt`, `Exchange.no_replay` |
| The presented grant identifier must match. A different code or internal lookup cannot revoke this token | `Exchange.exact_grant`, `Exchange.unrelated_replay_rejected` |
| Live authority, binding and observation checks for exchange, one winner at most, spent record and token created together, successful guarded revocation removes the token | `Exchange.valid_exchange`, `Exchange.stale_exchange`, `Exchange.second_exchange_fails`, `Exchange.exchange_records_origin`, `Exchange.replay_revoked` |
| Recovery joins the guarded update, epoch invalidation and permanent subject history. Receipt confirmation requires a matching request digest | `Exchange.recovery_identity`, `Exchange.confirmation_requires_match` |
| An uncertain guarded write succeeds only with a matching operation receipt. A mismatched digest cannot establish a failed precondition. | `Exchange.conflict_iff`, `Exchange.unknown_success_iff`, `Exchange.inconsistent_receipt` |
| Mailbox recovery preserves the original version across both stages. An account update blocks redemption. Replacement commits the audit, notification intent and receipt | `Exchange.recovery_link_binding`, `Exchange.stale_recovery`, `Exchange.recovery_commit` |
| Examples of both recovery stages, a non-consuming GET, wrong purpose, stale account and exact expiry | `Exchange.recovery_stages` |
| Examples of registration through recovery, replay revocation, invalid exchanges, stale credential replacement and a single-use confirmation | `Flow.Scenarios.registration_to_recovery`, `Flow.Scenarios.replay_response`, `Flow.Scenarios.invalid_exchanges`, `Flow.Scenarios.concurrent_recovery`, `Flow.Scenarios.confirmation_once` |

### [Administration](administration.md) and [setup](administration.md#initial-enrollment-and-administrator-continuity)

| Obligation | Lean theorems |
| --- | --- |
| Setup requires an open roster and sets its count to one. Stale competing attempts cannot commit. No removal of the last active administrator | `Administration.transition_safe`, `Administration.setup_unique`, `Administration.competing_change`, `Administration.last_admin` |
| Arbitrary finite successful membership changes preserve closure and a positive count from a valid initialized roster. Examples include a stale competing removal | `Administration.closed_forever`, `Administration.examples` |
| Administrative reads require a current active administrator. Changes consume correctly bound evidence once. Role changes preserve ID and keys and invalidate old authority | `Administration.current_administrator`, `Administration.fresh_proof`, `Administration.no_reuse`, `Administration.role_boundary` |
| Committed role changes also guard the roster version and preserve positive active membership. Removing a suspended account leaves the count unchanged | `Administration.role_and_roster`, `Administration.suspended_removal` |
| [Inventory](admin-storage.md) binds a cursor to the authorized viewer, session and scope. Guard counts fit the operation budget. A stale guarded page rejects. Filtering distributes over a stable partition | `AdminStorage.resume_bound`, `AdminStorage.guard_budget`, `AdminStorage.stale_page`, `AdminStorage.filtered_partition` |
| Census and current session authority. Archived D4 mail projection, eligible inventory and accepted-only publication reference. | `AdminStorage.census_append`, `AdminStorage.enrolled_blocks_bootstrap`, `AdminStorage.session_authority`, `AdminStorage.mail_budget_boundary`, `AdminStorage.mail_visibility`, `AdminStorage.publication_evidence`, `AdminStorage.mail_redaction`, `AdminStorage.mail_examples` |
| [Client creation and edits](client-administration.md) require current authority, exact version on changes, approval and immutable ownership | `ClientAdmin.create_admission`, `ClientAdmin.guarded_change`, `ClientAdmin.edit_approval` |
| A self-service creation uses a validated callback, the session account and a fresh Basic secret within registration and byte limits. Even after arbitrary changes, it has only `openid` and no extensions | `ClientAdmin.self_admission`, `ClientAdmin.self_history` |
| Other owners cannot view or act on an app. Only the enabled app's owner may rotate its secret. Operators may revoke or disable and require active ownership to re-enable. Owner deactivation disables owned registrations | `ClientAdmin.owner_isolation`, `ClientAdmin.self_actions`, `ClientAdmin.self_moderation`, `ClientAdmin.owner_deactivation` |
| [Self-service issuance](../formal/Flint/Developer.lean) requires the current session, bound proof, checked URI, vacant ID and confirmation | `Developer.issue_guard` |
| A projected registration change guards the account and policy, consumes the proof and records audit and receipt. Proof replay, stale account writes and competing registrations on the same policy snapshot fail. Closing an enabled app retires old authority even after later changes | `Developer.atomic_write`, `Developer.spent_proof`, `Developer.stale_account`, `Developer.competing_registration`, `Developer.closes_owned` |
| Delivery needs both a confirmed commit and a staged secret | `ClientAdmin.confirmed_only` |
| Versions and epochs never decrease. A committed secret rotation cannot be repeated with stale input | `ClientAdmin.monotone_history`, `ClientAdmin.stale_retry`, `ClientAdmin.rotate_once` |
| Registration changes block old exchanges. Disablement or revocation blocks prior UserInfo authority permanently. Surviving grants still require frozen and current permissions | `ClientAdmin.stale_code`, `ClientAdmin.permanent_revocation`, `ClientAdmin.frozen_disclosure` |
| A managed row survives valid file reloads. Examples exercise denial, rotation, disablement, re-enablement and revocation | `ClientAdmin.managed_reload`, `ClientAdmin.examples` |
| Explicit [language choice](localization.md) takes precedence for Japanese, English, Spanish and French. The selected range belongs to the input, has positive supported quality and ranks at least as high as each candidate. Earlier equal preferences win | `Localization.explicit_wins`, `Localization.maximum`, `Localization.chosen`, `Localization.first_at_tie` |
| English fallback when all ranges are ineligible. Examples of unsupported, malformed, zero quality, ranking and tied choices | `Localization.fallback`, `Localization.selection_examples` |
| Sequences of language choices and mail enqueues preserve the account, profile, session decision and language of already queued mail | `Localization.presentation_only`, `Localization.mail_snapshot` |
| [Issuer appearance](administration.md#issuer-appearance) uses the startup name and `mono` until saved. Any saved setting takes precedence. The parser admits only a bounded checked name and one of five built-in themes. Examples cover all five IDs and reject unsupported or unsafe input | `Appearance.defaults`, `Appearance.admitted_name`, `Appearance.examples` |
| A current authorized save with valid settings and revision capacity can succeed. A successful save consumes bound evidence, records the actor and advances the revision without wrapping. A competing edit using the old version fails even with fresh proof | `Appearance.can_save`, `Appearance.guarded_save`, `Appearance.single_use`, `Appearance.competing_save` |
| A save preserves RP ID, passkey eligibility, issuer, UserInfo subjects and claim decisions at the same instant. Already queued mail retains its sender address, display name, language and payload | `Appearance.identity_unchanged`, `Appearance.mail_snapshot` |

For [Issue #60](https://github.com/anaregdesign/flint/issues/60), the old connection example allowed initial identifier-only exchange without confirmation. The revised connection and session models block it. Further checks cover separate operator and account authority, stale writes following owner suspension, the two subject indexes, and lost secret responses. The policy guard models the single encrypted registry. URI parsing, source of randomness, serialization, actual Apply budgets, response delivery, page state clearing and browser consent rendering remain implementation checks.

The roster proof assumes correct classification of each guarded account transition and a reconciled initial census. A legacy roster with only suspended administrators may require Operator reinstatement before the positive-count invariant starts. The model assumes the verified evidence, normalized language ranges, cryptographic material, ownership attestation, deadlines, cursor integrity and file fingerprints. The implementation must test classification, concurrent activation, permission checks, serialization, one-time secret delivery, actual HTTP negotiation, translations and mail transport separately.

[Appearance.lean](../formal/Flint/Appearance.lean) models a version as its full binding and an audit entry by its actor. It assumes the adapter supplies trimmed input, accurate Unicode checks and an opaque version comparison faithful to the binding. Test these assumptions, shared storage, WebAuthn options, MIME encoding, contrast and responsive layouts separately.

### [Registration terms](administration.md#registration-terms) · [Terms.lean](../formal/Flint/Terms.lean)

| Obligation | Lean theorems |
| --- | --- |
| Built-in terms follow the interface language. Missing translations of a publication resolve only within that edition | `Terms.initial_language`, `Terms.same_edition` |
| Publication and reset require matching history, revision and fresh administrator proof. They advance the revision and record the actor. Neither the proof nor the old version can be reused | `Terms.guarded_publication`, `Terms.no_reuse`, `Terms.can_publish` |

### [Mail settings](administration.md) · [MailSettings.lean](../formal/Flint/MailSettings.lean)

| Obligation | Lean theorems |
| --- | --- |
| A permitted edit or reset can succeed. Each successful change checks the version and history, consumes fresh administrator evidence once, changes the revision and records the actor. The previous version fails even with another proof | `MailSettings.can_save`, `MailSettings.guarded_save`, `MailSettings.single_use`, `MailSettings.competing_save` |
| An override takes precedence over startup fields. Reset returns to the current environment. Keeping a password requires an available secret, the same host, port, TLS mode, trust source and user, and no CA upload. Replacement requires a nonempty pair and clearing requires an empty user | `MailSettings.precedence`, `MailSettings.reset_follows_environment`, `MailSettings.keep_bound`, `MailSettings.replace_requires_pair`, `MailSettings.clear_requires_anonymous` |
| Changes combine independent password, CA and client identity checks. Custom roots require an upload or the existing bundle at the same endpoint. Keeping a client pair requires unchanged host, port, TLS mode and trust with no CA upload. Both replacement and removal act on the whole pair | `MailSettings.configured`, `MailSettings.custom_roots`, `MailSettings.client_bound`, `MailSettings.client_changes` |
| Changing only the secret or certificate values leaves the administrator projection unchanged for a fixed revision. The lease preserves CA and client material. An authenticated lease uses the stored password or an exact startup target match. A mismatched file reference blocks delivery | `MailSettings.password_hidden`, `MailSettings.material_hidden`, `MailSettings.lease_bound`, `MailSettings.startup_reference` |
| Enqueue captures the sender address and custom display name or current issuer name. Changing mail settings preserves that snapshot. Sending requires the selected, verified TLS mode at the configured minimum of TLS 1.2 or 1.3, presentation of a configured client certificate and advertisement of the selected AUTH method when configured | `MailSettings.sender_name`, `MailSettings.mail_snapshot`, `MailSettings.verified_transport`, `MailSettings.transport_examples` |

[SMTP tests](../worker/internal/mail/transport_test.go) check STARTTLS and implicit TLS, PLAIN and LOGIN, client certificates, server trust, version floors, sender snapshots and private endpoint restrictions. [PEM tests](../core/smtptls/pem_test.go) use ephemeral certificates to check key matching, usage, expiry and rejection of malformed uploads.

[Issue #43](https://github.com/anaregdesign/flint/issues/43) models normalized fields, validated PEM inputs and typed credential actions in Lean. A fresh revision models an independently generated nonce. The guarded save represents one committed transaction. The transport model takes certificate verification, client certificate presentation, negotiated mode and TLS level, and advertised mechanisms as inputs. Test the actual AUTH exchange separately. Test input validation, version encoding, encryption at rest, secret redaction in HTTP responses and logs, network destination checks, actual TLS handshakes, and the attachment of transport settings at claim time separately. The Worker rejects missing snapshots. Test that boundary in the SMTP adapter.

### [Shared issuer](shared-issuer.md) · [SharedIssuer.lean](../formal/Flint/SharedIssuer.lean) and [Admission.lean](../formal/Flint/Admission.lean)

| Obligation | Lean theorems |
| --- | --- |
| Sign-in preserves membership. Only an explicit join enters membership. Local restrictions survive the user actions and a change at one service preserves others | `SharedIssuer.login_preserves`, `SharedIssuer.only_explicit_join`, `SharedIssuer.restricted_stays`, `SharedIssuer.service_isolation` |
| Match the validated principal. Require fresh evidence for writes. Reject absent, expired and delayed evidence at the 60-second boundary | `SharedIssuer.exact_evidence`, `SharedIssuer.cutoff`, `SharedIssuer.unavailable`, `SharedIssuer.boundary_examples` |
| An application continuation requires authenticated, live browser-bound authorization | `SharedIssuer.browser_binding` |
| Admission bounds each counter. Signup pause leaves recovery unchanged. Reserve separate capacity and reject early resends even at a new window | `Admission.quotas`, `Admission.pause`, `Admission.reserved`, `Admission.no_early_retry`, `Admission.boundaries` |
| Incompatible deployment markers block initialization, restore and both serving roles | `Replicas.incompatible_closed` |
| Collector and operator credentials cannot authorize one another's endpoints | `Admission.separation` |

The RP model starts with validated UserInfo evidence for one token. Its clock is measured in seconds. The last old success must have started no later than revocation. Network delays consume the same budget. Verify clocks, actual token validation, browser capability detection, application membership storage and write authorization in the implementation. Admission models a guarded lane for one purpose and address. Verify normalization, channel selection, gateway configuration, counter serialization and SMTP delivery separately.

The first review separated SSO from membership and the consent generation from the grant generation. A second pass checked withdrawal followed by new approval, disconnection followed by reconnection, demotion with protected recovery, a cooldown crossing a window, and a delayed RP reply at exact expiry. These cases rule out silently restoring previously retired authority.

### [Connections](connections.md) · [Connection.lean](../formal/Flint/Connection.lean)

| Obligation | Lean theorems |
| --- | --- |
| First connection and reconnection block silent reuse even with no requested claims. New personal claims need explicit approval | `Session.unconnected_requires_consent`, `Connection.approval_required`, `Connection.first_use` |
| Generations never decrease. Withdrawal preserves subject eligibility while retiring all earlier personal permissions. Disconnect retires all earlier grants even after reconnecting | `Connection.monotone_history`, `Connection.withdrawal_final`, `Connection.disconnect_final` |
| The guarded connection write and token issuance commit together. Stale connection generations or record versions prevent exchange | `Exchange.connection_commit`, `Exchange.stale_connection` |
| Examples of identifier-only SSO, consent, explicit reconnection and rejected zero generations | `Connection.examples` |

The model assumes one decoded connection per issuer, account and client, accurate generation snapshots on paused consent, codes and tokens, and a correctly validated affirmative browser decision. Check browser and session binding, proof consumption, bounded counter increments, concurrent writes and deletion cleanup separately.

### [Personal security](self-service.md) · [SelfService.lean](../formal/Flint/SelfService.lean)

| Guarantee | Lean theorems |
| --- | --- |
| A fresh proof binds the session, owner, history, revision and deadline. A page returns at most 20 matching sessions. Individual revocation leaves all other sessions intact | `SelfService.proof_binding`, `SelfService.bounded_page`, `SelfService.revoke_exact` |
| Revoking all keeps the key set. Loss removes the selected key while preserving the others. Old epochs stay invalid across account events | `SelfService.revoke_all`, `SelfService.loss_exact`, `SelfService.all_prior_revoked` |
| Protection requires another passkey at opt-in. A locked ordinary account needs independent verification. Demotion and replacement preserve protection | `SelfService.protection_policy`, `SelfService.locked_recovery`, `SelfService.demotion_keeps_lock`, `Account.replacement_keeps_lock` |
| The passkey change projection binds account and evidence versions and commits notification, audit and receipt together. A consumed proof cannot be reused | `SelfService.key_change_atomic`, `SelfService.reused_proof_rejected` |

The model assumes validated WebAuthn, eligibility of operator evidence, a guarded account snapshot and correctly computed session deadlines. Check private key labels and dates, protected recovery issuance and delivery, session cursor scope, stale races, overflow and actual storage budgets separately.

### [Access options](access-options.md) · [AccessOptions.lean](../formal/Flint/AccessOptions.lean)

| Guarantee | Lean theorems |
| --- | --- |
| Invitation-only signup requires an invitation and yields a pending ordinary account | `AccessOptions.invitation_gate` |
| An offline code must match the current ordinary, active, unprotected account and address. Redemption removes the code from the usable set | `AccessOptions.redemption_policy`, `AccessOptions.single_use` |
| Linking requires fresh passkey evidence, a verified provider identity and an unused mapping. External sign-in checks both directions and has at most one owner | `AccessOptions.explicit_link`, `AccessOptions.exact_login`, `AccessOptions.unique_owner` |
| Clearing access options prevents both login and recovery through the retired credentials | `AccessOptions.retired_denied` |

The model assumes a validated invitation, a guarded account and reverse lookup, distinct code digests and a verified provider callback. Check actual TLS, issuer discovery, provider assertions, browser state, delivery and guarded persistence separately. Offline redemption authorizes only a replacement ceremony.

### [Account center](account-center.md) · [Center.lean](../formal/Flint/Center.lean)

| Rule | Lean theorems |
| --- | --- |
| Acceptance requires the matching account, edition and available translation. A later custom edition requires another decision | `Center.acceptance_binding`, `Center.reaccept` |
| Closure requires issuer deletion, the current version and confirmed service outcomes. A fresh exchange reopens its own review | `Center.completion`, `Center.reopened`, `Center.review_isolation` |
| Selective withdrawal keeps the other permissions but retires the earlier token’s personal disclosure | `Center.exact_withdrawal`, `Center.stale_permissions` |

The adapter supplies validated session and passkey evidence, translation membership, a distinct edition version and all known services under guarded reads. The model cannot establish that external services completed their work or that the administrator notified the requester. See the [account center checks](../core/identity/center_test.go).

### [OAuth grants and logout](oauth.md) · [OAuth.lean](../formal/Flint/OAuth.lean)

| Guarantee | Lean theorems |
| --- | --- |
| A terms decision, API access or offline access blocks silent session reuse. An API grant cannot disclose a subject or personal fields through UserInfo | `Session.explicit_approval`, `UserInfo.api_excluded` |
| API authorization requires an exact enabled confidential target and the same nonempty operator owner. Self-service clients cannot participate | `OAuth.audience_control` |
| Introspection of a family access token requires its authenticated confidential audience and live deadlines. Recovery status requires the original and live first-party approval for a UserInfo grant | `OAuth.only_audience`, `OAuth.recovery_check` |
| A rotation preserves the audience, scopes and deadline. The shared version and new handles commit together and a stale rotation cannot commit again | `OAuth.rotation`, `OAuth.atomic_rotation` |
| Replay of a rotated handle before expiry retires the family. An absent family or ended session blocks refresh and introspection. A trace exercises the intended audience and a rejected one | `OAuth.replay_revokes`, `OAuth.revoked_stays_dead`, `OAuth.end_session`, `OAuth.example_trace` |

The family model assumes verified opaque handle lookup, a unique lineage, current account and client policy evidence, an exact target and serialized guards. The model projects rotation onto one family key and the two issued handles. Check the remaining operations and receipt, registration validation, consent subset, browser confirmation, signature verification, redirects, event transport and API authorization independently. [Protocol tests](../core/oidc/oauth_test.go) and the [Go client test](../core/oidc/sdk_test.go) exercise real HTTP handlers with in-memory storage and seeded authentication. These tests do not qualify native app links, physical browsers or delivery to a production service.


### [Service operations](platform.md) · [Platform.lean](../formal/Flint/Platform.lean)

| Guarantee | Lean theorems |
| --- | --- |
| A delegated actor needs the exact role and protection. A delegated write requires the client role and fresh evidence. Reassignment rejects the old epoch | `Platform.delegated_scope`, `Platform.delegated_write`, `Platform.retired` |
| A prepared delivery requires the current history, live deadline, enabled recipient and original destination. A configured restore comparison requires the previous history option and equal digests | `Platform.bound_delivery`, `Platform.checked_restore` |

The model assumes an authentic session, validated role and proof inputs, accurate timestamps, trusted destination digests and a fenced Namespace. Check lease races, TLS, HMAC inputs, backup custody, revocation propagation and application behavior in the implementation and deployment.

## Implementation checks

[Issue #12](https://github.com/anaregdesign/flint/issues/12) links the implementation order and acceptance criteria. [Local checks](../README.md#local-checks) mirror the two CI workflows. Lean checks the model. The following tests exercise selected implementation paths.

- **Service integration** · [Outbox and delegation](../core/identity/events_test.go) exercise retries, changed destinations, role replacement and checkpoints. [HTTP tests](../server/internal/httpserver/platform_test.go) check upload validation and private management access. [TypeScript tests](../sdk/typescript/test.mjs) use a simulated provider. [Alternative access](../core/identity/access_test.go) covers explicit linking, recovery and invitations. [Compose](../scripts/compose-smoke.sh) compares two reads of the same stopped deployment. An independent production restore remains an operator check.
- **Developer applications** · [Core tests](../core/oidc/owned_test.go) exercise client policies, admission ceilings, suspension races and credential rotation. [Browser API tests](../server/internal/httpserver/clients_test.go) reject stale proofs, untrusted origins, cross-account changes and unconfirmed secret delivery. [Two-replica tests](../server/integration/oidc_test.go) register through HTTP, compare public subjects and invalidate a credential on the other replica. [Browser journeys](../web/e2e/integrated.spec.ts) exercise the developer flow using a virtual authenticator.
- **Shared issuer** · [Two HTTPS applications](../core/identity/shared_issuer_test.go) use separate clients, local records and a real authorization code exchange against a test issuer. The driver validates the callback and signed ID token. It checks separate names, explicit joining, local restrictions, leaving, recovery, loss, suspension, deletion with an offline endpoint, non-reassignment and disconnect. [RP tests](../core/client/session_test.go) inject delayed, stale and malformed evidence. The tests use simulated WebAuthn, mail and storage. An endpoint restart with retained state models an unavailable service.
- **Connections and personal security** · [OIDC tests](../core/oidc/connections_test.go) cover first-party consent, withdrawal, reconnection, stale authority, unversioned tokens and browser binding. [Session and key tests](../core/identity/security_test.go) and [HTTP tests](../server/internal/httpserver/self_test.go) exercise session pages, proof binding, locked recovery, notifications and revocation. [Browser journeys](../web/e2e/integrated.spec.ts) cover passkeys, protection, sessions and app disconnect with the running issuer.
- **Operational boundaries** · [Admission tests](../core/identity/admission_test.go) exercise pause, contention, cooldown, independent budgets and ambiguous commits. [Format rejection](../core/identity/upgrade_test.go) and [restore](../core/identity/restore_test.go) use an in-memory store. Restore assumes complete independent evidence and tests reconciliation of selected changes. Real backup custody, evidence completeness, cluster isolation and storage recovery are operator checks.
- **Go** · [Configuration](../server/internal/config/runtime_test.go), [lifecycle](../core/identity/lifecycle_test.go), [transactions](../core/identity/store_test.go), [HTTP boundary](../server/internal/httpserver/server_test.go) and [OIDC](../core/oidc/server_test.go) Fake clocks, isolated state and injected uncertain outcomes cover exact expiry, contention, history fencing, revocation and key policy.
- **Administration** · [Issue #23](https://github.com/anaregdesign/flint/issues/23) covers [activation and role races](../core/identity/administration_test.go), [inventory and mail visibility](../core/identity/list_test.go), [HTTP disclosure and language negotiation](../server/internal/httpserver/admin_test.go), [client policy and revocation](../core/oidc/admin_test.go) and [localized MIME content](../worker/internal/mail/mail_test.go).
- **Profile and delivery settings** · [Profile tests](../core/identity/lifecycle_test.go) and [client and token tests](../core/oidc/admin_test.go) check permitted claim names. [Mail settings tests](../core/identity/smtp_test.go) check rejected writes, password rotation, redaction and sender snapshots across transport changes.
- **Browser** · [Playwright](../web/README.md#browser-checks) exercises the deployed bundle, including narrow layouts, and a real Go issuer with Chromium WebAuthn, PKCE, token verification and UserInfo. The [integrated tests](../web/e2e/integrated.spec.ts) exercise Japanese setup, language switching, denial of ordinary users and fresh administrator proofs for account and client changes. Virtual authenticator, test mailbox and in-memory Store. A narrow viewport does not qualify a mobile browser.
- **Appearance** · [Settings tests](../core/identity/appearance_test.go) cover defaults, validation and guarded updates. [Concurrent saves](../server/integration/settings_test.go) exercise two replicas. Browser tests cover the preview, theme selection, reload and signing in with a pre-existing passkey. The image check compares the service name with the mail sender and the WebAuthn registration options.
- **Passkey selection** · [Login tests](../core/identity/login_test.go) and [HTTP tests](../server/internal/httpserver/login_test.go) cover discoverable requests, retired fields and challenges, confirmation and rejection. Browser and integrated tests cover blocked storage, cleanup, cancellation, failed verification and switching between two accounts during OIDC authorization.
- **Profile initialization** · [Lifecycle tests](../core/identity/initial_profile_test.go) and [HTTP tests](../server/internal/httpserver/initial_profile_test.go) check independently validated hints and the activation boundary. Browser tests cover choice grouping, clearing, SVG stability, explicit preview and image failure.
- **Terms and relay presets** · [Publication tests](../core/identity/terms_test.go) and [administrator API tests](../server/internal/httpserver/admin_test.go) exercise content validation, access, stale revisions, reset, audit and public views. [Replica tests](../server/integration/settings_test.go) publish four full-size translations and restore the defaults across replicas. Web tests switch languages, preserve pending forms, preview plain text, verify fallback and retry, and exercise Gmail and Workspace relay credentials without external delivery.
- **Flashlight SDK** · [Adapter tests](../core/flashlightstore/store_test.go) check the unpadded base64 encoding, exact expiry, malformed documents, batch validation and the Protobuf name of the unknown commit detail. The [RPC test](../core/flashlightstore/rpc_test.go) checks that a lost Namespace triggers a read-only routing check after `Apply` returns `NOT_FOUND`. The [SDK alias change](https://github.com/anaregdesign/flint/issues/50) preserves the guards, storage budgets, Namespace scope and pagination assumptions of `Apply` and `AdminStorage`.
- **Storage** · [Integration tests](../server/integration/) run through two Carabiner replicas backed by three Hitch Stores, including concurrent code redemption and replay revocation. [Namespace isolation tests](../server/integration/flashlight_test.go) exercise identical keys in separate Namespaces, scoped continuation tokens and an unregistered Namespace. The OIDC test starts at an authenticated session. Store node failover and point-in-time recovery require separate qualification.
- **Image** · [Compose smoke](../scripts/compose-smoke.sh) checks TLS, Discovery, STARTTLS, email verification, private setup handoff, replay rejection, shutdown and continuing an enrollment on another replica. Temporary credentials, loopback routing and Mailpit. [Kubernetes checks](../deploy/kubernetes/manifest.test.ts) validate manifest wiring only.

Repeat the [pre-launch checks](operations.md#before-launch) with the chosen operational infrastructure and physical devices. Pull requests and pushes to `main` run validation only. A separate [release workflow](operations.md#publish-a-container-image) publishes and verifies both multi-platform images for new version tags. Deployment is an independent step.

## Assumptions and remaining tests

- **Login.** [Login.lean](../formal/Flint/Login.lean) assumes the adapter supplies a live challenge, the account selected by the verified assertion and a guarded snapshot. Test WebAuthn, request parsing, challenge retirement, commit handling, cookies and storage separately.
- **Terms.** The model assumes validated translations, distinct revisions, guarded reads and atomic writes. Test actual encodings, size limits, translation content, rendering, persistence and recovery from read failures separately. Legal suitability requires operator review.
- **Startup.** Lean receives the arguments after the executable, the presence and exact value of the Namespace name and the whole seconds from the environment. It assumes correct extraction of present and absent values and parsing of the durations. The [Go tests](../server/internal/config/config_test.go) and [runtime checks](../server/internal/config/runtime_test.go) cover syntax, bounds and diagnostics. The [entry point tests](../server/cmd/flint/main_test.go) exercise early rejection. Session tests change the limits with existing sessions still present.
- **Accounts.** `Account.step` describes one change. `runWithReservations` checks a single account's history against a supplied set of already reserved credential IDs. `run` starts without earlier reservations. The implementation must atomically prevent competing enrollments across accounts. Mailbox recovery models both stored grant stages. Administrator verification enters the lifecycle as independent evidence. Test its separate grant issuance and redemption in the implementation.
- **User data.** `Account.State` tracks abstract lifecycle facts, including the former email label after deletion. `UserData.store` defines the logical account and profile fields allowed in storage. Separate non-reuse reservations survive. Empty input clears a field. Nonempty values are assumed validated. Browser APIs, tag canonicalization, time zone data, seed derivation and image loading are outside the model. The race proof isolates account and profile operations. Test real encodings, erasure, log contents, cleanup deadlines and backup restore separately.
- **Identity.** Registration authority, HTTPS URI validation and exact redirect storage must be checked by the adapter. Cryptography supplies opaque candidates. The ledger is partial and can reject allocation. Fresh account IDs, credential reservations and retention of retired subjects are required, including across restore. Finite identifier space gives no guarantee of perpetual allocation.
- **Authentication.** Verified WebAuthn assertions, mailbox proofs, administrator authority, TLS, secret digests, S256 computation and clock readings enter the model as evidence. The session decision checks resolved claims and selects the next interaction. Test parsing, completion of combined prompts, browser binding, origin checks, nonce handling, token signatures and secure transport. Abstract IDs and times use natural numbers. Check bounds before conversion and deadline arithmetic.
- **UserInfo.** `UserInfo.View` represents current records validated together. The model checks the token's key and version and uses its client and account to select consent. It assumes correct decoding of the issued token, registration, profile and approvals. Test their actual guarded reads and payloads, including intervening withdrawals. The decision does not prove that a byte sequence came from a particular exchange.
- **Storage.** The model maps Namespace names to independent histories of key presence and update times. It assumes the adapter uses the selected handle for all operations and Flashlight routes each name to the correct Keyspace. Check the actual RPC fields, missing-key results, index probes and pagination separately. Flashlight must atomically serialize competing operations, preserve per-key time freshness through recreation and bind each observed value to its true key and time. The adapter supplies measured budgets. Test index expansion, encoded sizes, operation digests, spent-code contents and the payloads of enrollment, audit and notification records. The Go SDK, Flashlight and Hitch implementations remain outside the proofs.
- **Availability.** Replica attempts observe one shared history. The proofs bound successful state transitions. They do not guarantee a response, a scheduled retry, eventual revocation, delivery of email, or data availability. A safe restore requires fencing, independent reconciliation evidence and a fresh history. Verify the [release scenarios](external-specification.md#operations-and-release-acceptance) against the running system before launch.


## Independent Worker and stateless replicas

The scale, partition and replica checks apply to the deployment.
The FL-WAKE, D1–D5, Outbox, Jobs and Push v2 rows below describe
[the archived delivery format](legacy-delivery.md). These proofs do
not describe v0.15.0 settlement. See [FJ-01–06](#asynchronous-operations)
for the production path.

| Safety property | Lean theorems |
| --- | --- |
| FLINT-SCALE-01. Every intended partition has an observed operation under the admission bound. | `Scale.coverage` |
| FLINT-SCALE-02. Distinct identities, positions and terminal actions with complete delivery evidence. | `Scale.unique`, `Scale.coverage` |
| FLINT-SCALE-03. Matching stopped fingerprints, ordered launches, five distinct confirmations before expiry. | `Scale.preserved`, `Scale.grants_match`, `Scale.swapped`, `Scale.examples` |
| FL-MANY-02. Both partition heads start before either retry. Every observed offset settles independently. | `PartitionProgress.settled_both`, `PartitionProgress.both_before_retry`, `PartitionProgress.progress_examples` |
| FL-WAKE-01. Confirmed Outbox writes set one pending bit without interrupting current work. | `Wake.commit_exact`, `Wake.offers_exact`, `Wake.unresolved`, `Wake.coalesce` |
| FL-WAKE-02. A busy consumer cannot take a second wake. A pending signal survives completion, and a new event can recover after a missed hint. | `Wake.single_consumer`, `Wake.wake_during_scan`, `Wake.recovery_example` |
| Replica admission is read-only. Initialization requires completion evidence. Deployment changes fence stale replicas. | `Replicas.startup_iff`, `Replicas.startup_read_only`, `Replicas.restore_requires_evidence`, `Replicas.interrupted_init`, `Replicas.finish_requires_all`, `Replicas.initializer_fenced`, `Replicas.initialized_replicas`, `Replicas.trace_preserves_fences`, `Replicas.stale_writer_trace` |
| D2. Only a newer Whistle attempt can claim for I/O. Starting requires more than five seconds. Only live confirmed terminal completion can ACK an external call. Competing attempts, crash, stale completion and immutable publication on failure. Closed rows stay closed over traces. | `Jobs.rank_order`, `Jobs.no_replay`, `Jobs.send_margin`, `Jobs.initial_safe`, `Jobs.claim_guard`, `Jobs.unknown_claim`, `Jobs.lease_bound`, `Jobs.stale_completion`, `Jobs.expiry_replaces`, `Jobs.retry_bound`, `Jobs.ack_iff`, `Jobs.expired_never_sends`, `Jobs.trace_safe`, `Jobs.recovery_examples` |
| D1 to D2. A claim binds an eligible Push to its publication. Quarantine blocks claims. An accepted binding survives replies, competing recoveries and stale attempts. | `Delivery.changed_iff`, `Delivery.quarantine_blocks`, `Delivery.replacement_guard`, `Delivery.accepted_trace`, `Delivery.competing_recovery`, `Delivery.early_push_example` |
| D1, D3. Late replies cannot alter a claimed job. Four-second admission margin, durable rollback latch, quarantine and guarded continuations including empty pages. | `Outbox.no_resurrection`, `Outbox.stale_reply`, `Outbox.receipt_stable`, `Outbox.conflict_quarantine`, `Outbox.claim_wins`, `Outbox.publish_fence`, `Outbox.exact_boundary`, `Outbox.rollback_latch`, `Outbox.lookup_only_stable`, `Outbox.accepted_stable`, `Outbox.competing_progress`, `Outbox.no_skipped_suffix`, `Outbox.empty_page`, `Outbox.finish_walk` |
| D3. Each nonterminal chunk consumes 1–20 items with a strict suffix, advances the same parent without overflow and fences late replies. | `Outbox.bounded_progress`, `Outbox.overflow_fenced`, `Outbox.old_step_fenced` |
| D1, D2, D4. Authenticated v2 route, positive dispatch time, inward rounding, deadlines and durable outcomes for acknowledgement. | `Push.exact_scope`, `Push.mail_scope`, `Push.positive_dispatch`, `Push.boundary_examples`, `Push.inward`, `Push.empty_window`, `Push.untimed`, `Push.request_budget`, `Push.send_budget`, `Push.no_send_on_reconcile`, `Push.ack_iff`, `Push.no_early_ack`, `Push.terminal_ack`, `Push.delivery_examples` |

### Archived delivery model

[Issue #67](https://github.com/anaregdesign/flint/issues/67) supersedes the
retry and recovery rules of #58 at a3b048f. Formerly an occupied claim
could ACK and a failed send scheduled a new generation. Remove that
recovery transition (#64). A crash followed by a duplicate before claim
expiry must leave Whistle able to retry. A temporary failure clears only
the claim on the same publication. No accepted work is polled (#62).
A conflicting admission is quarantined. Outbox checks nanoseconds,
including the four-second margin and the irreversible lookup-only latch
(#63). Jobs and Push use milliseconds after conservative projection.
Zero dispatch time is rejected even for undated purges (#66).

[Reconciliation tests](../core/identity/reconcile_test.go) exercise D1.
[Execution tests](../core/identity/jobs_test.go) cover D2 and bounded D3
progress. [Admin tests](../core/identity/list_test.go) exercise D4.
[Compose](../scripts/compose-smoke.sh) exercises independent Server and
Worker lifetimes and [Whistle operations](../scripts/whistle-smoke.py).
The [SDK check](../worker/check-sdk.sh) exercises the pinned Remote client and Push decoder directly.

### D5 · Executable comparisons for #62–67

After building Lean, run [scripts/check-delivery.sh](../scripts/check-delivery.sh)
from the repository root. The [glossary check](../scripts/check-delivery-glossary.py)
checks D1, D2 and the first guarded write rule in Failures and restore.
Review new words in these passages against the [19 terms](worker.md#delivery-and-receipt-glossary)
and the existing vocabulary. The check flags unknown spellings and duplicate
terms. Review definitions and guarantees manually before updating blob IDs.
The Specification workflow retains four Core fixtures and tests their
709 vectors. The archived 48 transport windows are no longer used for
commands. The broker message has no transport expiry.

- D1 · [OutboxOracle](../formal/OutboxOracle.lean) supplies 144 decisions
  for [TestOutboxOracle](../core/identity/outbox_test.go), crossing four
  admission states with three kinds of evidence at twelve nanosecond offsets.
- D2 · [JobsOracle](../formal/JobsOracle.lean) supplies 528 two-delivery
  traces for [TestJobsOracle](../core/identity/jobs_oracle_test.go).
  Compare ACK, external call count and persisted state at each step.
  Cross four outcomes (success, temporary error, RCPT rejection and lost
  completion write) with eleven times and three second requests (replay,
  new attempt and Redrive). The first claim can expire at 30 seconds in
  Core. HTTP Push also applies the shorter transport and request limits.
  At 55 seconds of a 60-second lifetime a claim can commit, but sending
  cannot start. The original model incorrectly allowed that send.
  A released claim also previously allowed replay of the same attempt.
  Copy the authenticated position on acquisition. Keep it on release.
  The model represents the pair by its unbounded rank and the Go code
  compares it directly. The broker alone advances it.
- [ConformanceOracle](../formal/ConformanceOracle.lean) adds 32 claim
  cases (#62, #64), five guarded write outcomes (#65) and 48 wire windows
  (#66). [TestClaimsOracle](../core/identity/claims_oracle_test.go) reads
  the durable binding and attempt after a failed completion write. It
  covers pending, lookup-only, quarantined and accepted states, including
  a mismatched publication at the exact claim deadline. The comparison
  assumes an authenticated Push and a valid reference. A Whistle status
  is never an input to this decision.
- [TestReceiptsOracle](../core/identity/store_test.go) distinguishes
  a definite rejection from an inconsistent operation receipt after a
  committed change. It checks the first result, the persisted row and
  exactly one Apply. The model covers a fresh write within its deadline.
  The tests separately check closed transactions and late confirmation.
  The former [transport comparison](https://github.com/anaregdesign/flint/blob/v0.14.0/worker/internal/whistle/windows_oracle_test.go)
  applies only to v0.14.0.
- [TestCompetingPushAfterLostClaim](../core/identity/claim_race_test.go)
  loses the claim reply and receipt read, overlaps a duplicate and then
  races two newer Pushes for one expired claim. Only one send occurs.
  [TestPushAfterAdmissionConflict](https://github.com/anaregdesign/flint/blob/v0.14.0/worker/internal/whistle/client_test.go)
  runs the HTTP handler with a counting sender and a local Connect broker.
  It distinguishes a conflicting producer ID, a temporary lookup failure
  and a Push for another publication. These injections use a serializable
  test store and simulated mail delivery.
- Detection check · In isolated Go overlays, acknowledging a busy claim
  failed `lost/0/1/ok`. Removing the replay check failed `temporary/0/1/ok`.
  Five further mutations failed the corresponding oracle. Removing the
  quarantine or publication guard caused a send, accepting the exact
  four-second margin changed latch to publish, mapping a receipt mismatch
  to `ErrConflict` changed the caller result and permitting zero dispatch
  produced a wire window at the Unix epoch. The unmodified code passed. A newer SMTP observation wins
  over an older concurrent rejection in `TestNewerSMTPObservationSurvivesEarlierRejection`.
- D3 and D4 · `TestEventFanoutBoundAndStaleCompletion`,
  `TestAdvanceStepOverflow`, `TestJobReconciliationFencesHistoryAndPreservesPurge`
  and `TestConsoleBoundary` exercise the actual split, restore, and Admin
  boundaries. Compose exercises SMTP outage and recovery on one publication,
  plus an intentionally invalid event on a disposable two-attempt policy.
  These examples do not establish production retry timing or throughput.

Proofs assume a trusted clock, fresh per-row versions, checked arithmetic,
verified actor and context, one guarded decision per step and valid storage
and receipt semantics. The models do not establish that queues drain,
timers fire, an external service deduplicates or the Go implementation is
equivalent to Lean. Exercise these boundaries with Go tests and the isolated
Compose stack. Reproduce late claim completions, admission ambiguity,
restores, interrupted sweeps and Worker execution with all Servers stopped.

### [Carabiner access](carabiner.md) · [Carabiner.lean](../formal/Flint/Carabiner.lean)

[Issue #72](https://github.com/anaregdesign/flint/issues/72) covers both product destinations.
The Lean model takes the logical name and classified origin, document
certificate, publisher certificate, identity separation, ingress and Push
credential inputs. It assumes the public SDKs reach the configured origin.

| Obligation | Lean theorems |
| --- | --- |
| FLINT-CAR-01. Require a single origin, explicit Namespace and Document identity. | `Carabiner.storage_iff`, `Carabiner.slug_exact`, `Carabiner.exactName`, `Carabiner.accepted53`, `Carabiner.rejected54`, `Carabiner.rejectPhysical` |
| FLINT-CAR-01. Publish and Document identities must differ. Authenticated ingress affects only Push credentials. | `Carabiner.server_iff`, `Carabiner.worker_iff`, `Carabiner.worker_ignores_publisher`, `Carabiner.server_ignores_push`, `Carabiner.shared_rejected`, `Carabiner.ingress_only_for_push` |
| FLINT-CAR-03. The Server uses distinct Document and Publish identities. The Worker uses a Document identity and four bearer routes or authenticated ingress. | `Carabiner.supported` |

After `lake build`, run `scripts/check-carabiner.sh` from the repository
root. It checks the [glossary](carabiner.md#glossary), regenerates all
640 inputs (ten names and 64 combinations of flags) with [the oracle](../formal/CarabinerOracle.lean) and compares
the decisions for storage, Server and Worker with the Go loaders and parsed certificates in
`TestCarabinerOracle`. The Server exercises mTLS Publish and LookupPublish, transport failures and conflicting evidence. The [SDK check](../worker/check-sdk.sh) tests the released Push decoder. The existing delivery checks cover durable
claims and race recovery. FLINT-CAR-02 requires the live
[fixture](../scripts/flashlight-test.sh) and [restart check](../scripts/compose-smoke.sh).
Lean does not verify certificate chains, production grants, cluster
durability or all failures during replacement.

With `FLINT_TEST_OTHER_NAMESPACE=preview` the fixture exercises `TestFlashlightNamespaceIsolation` and `TestNamespacePublication`. The latter uses the same issuer inputs, job and publisher on two Namespaces, restarts the first replica, and checks both the recovered receipt and independent lookup on the other Namespace. `TestNamespacePrecedesDelivery` checks that a mismatched Push never starts work. With both Servers stopped and delivery paused, `TestPendingMail` checks five durable publications and unchanged documents across a Carabiner restart. Namespace allocation, operator configuration across external deployments and availability during arbitrary failures remain deployment assumptions.

### Archived wake evidence

[Issue #75](wake.md) models one atomic slot and one consumer at a time.
`WakeOracle.lean` enumerates 16 combinations of busy, pending, commit
confirmation and Outbox write. `scripts/check-delivery.sh` regenerates
the decisions and compares them to Core. The same gate checks all words
in the wake appendix against its seven terms and reviewed vocabulary,
including rejected mutations. Core retains the legacy wake comparisons. The HTTP wake handlers and their tests were removed. Only the five-mail sample remains in the Compose smoke. The model assumes
correct input classification and an admitted consumer, and proves no
network, scheduling, storage, confidentiality, eventual delivery or
latency guarantee.

### Finite partition progress

[Issue #76](subscribe-many.md) adds 100 `PartitionOracle.lean` pairs for
`scripts/partition_progress.py`. The Compose smoke applies the same
predicate to actual Whistle histories and cursors. Go CI checks the
module graph for FL-MANY-01. FL-MANY-03 keeps the #75 mail sample separate
from this workload. Lean takes the counts, clocks and identities as given.
It does not prove that the service will produce the observations or that
the topology or scheduler satisfies a fairness guarantee.

## Scale checks

[FLINT-SCALE-01 through FLINT-SCALE-03](scale.md) use
[the Lean model](../formal/Flint/Scale.lean) and
[the executable checker](../scripts/scale_evidence.py).
CI compares 473 generated cases in `scripts/check-delivery.sh`.
These include missing partitions, duplicate effects, crossed identities,
stale fingerprints and equality at expiry. The independent live matrix
runs `scripts/scale-smoke.sh` against isolated Stores using the public
Whistle and Flashlight APIs and a separate operator tool.

- **FLINT-SCALE-01** checks every offset and terminal action, including
  repeated publication of one immutable ID and several distinct IDs on
  one partition. Different IDs may use different partitions even with
  a common correlation ID. There is no cross-partition order. Reservation
  timestamps can precede admission. Report interval overlap separately
  from the observed in-flight count. The nine-leader test
  requires all three shared slots to remain occupied during two observations
  while the isolated Push target is suspended. No throughput ratio or
  universal bound follows from the observations.
- **FLINT-SCALE-02** checks observed owners and epochs on join, graceful
  handoff and abrupt loss. Read the `target_first_ms` observation for the
  queued partition. Other partitions can deliver earlier. On abrupt loss
  partition zero remains unmanaged. The successor must wait for lease
  expiry. The test assumes a common Docker clock and gives each operation
  one observed terminal effect. Retried Push requests remain separate.
- **FLINT-SCALE-03** checks the stopped records before both launches.
  Restart timestamps are seconds from the original pre-check origin.
  Each confirmation refers to a distinct expected mailbox. Verify one
  message per recipient, a matching WebAuthn username for each grant,
  one link consumption and rejection of replay.
  Wall times include Docker startup and observation costs. These finite
  runs do not establish fairness, an SLA or delivery under indefinite
  failure. The release evidence records image digests, routes, intervals
  and failed attempts separately on [Issue 78](https://github.com/anaregdesign/flint/issues/78).
