# Verifying the Flint specification

Run these commands from the checkout with Elan and Git installed. The project pins Lean 4.37.0 and uses Lean's standard libraries only.

```sh
cd formal
lake build
lake env lean -DwarningAsError=true Verify.lean
```

The [CI workflow](../.github/workflows/verify.yml) runs both steps for pull requests and pushes to main. The second step audits the imported modules and theorem dependencies and resolves the theorem references below. It also checks the reviewed Git blob ID of the [external specification](external-specification.md). When changing the contract, review the model and witnesses first, then update the ID in [Verify.lean](../formal/Verify.lean) with `git hash-object ../docs/external-specification.md` from `formal/`. A matching hash records the reviewed text. It cannot establish that a natural-language requirement was translated correctly.

## What the proofs cover

Names in the tables are relative to the `Flint` namespace. Theorems quantify over their stated inputs. Rows marked “Examples” use concrete values to check that acceptable paths exist and representative invalid inputs are rejected.

### [Pairwise identity](external-specification.md#pairwise-identity) · [Identity.lean](../formal/Flint/Identity.lean)

| Obligation | Lean theorems |
| --- | --- |
| Only approved pairwise registrations, one default host or all redirects covered by an HTTPS sector manifest, no remapping | `Identity.registration_policy`, `Identity.public_rejected`, `Identity.default_host`, `Identity.manifest_coverage`, `Identity.sector_pinned` |
| The binding ledger starts consistent. Successful allocation writes both directions, preserves existing entries and maintains the invariant over arbitrary histories | `Identity.empty_invariant`, `Identity.allocate_writes`, `Identity.allocate_invariant`, `Identity.allocate_stable`, `Identity.history_invariant`, `Identity.history_stable` |
| Nonempty ASCII under the length bound, unique owner, no rebinding or reuse even for a newly registered account | `Identity.subject_format`, `Identity.unique_binding`, `Identity.binding_pinned`, `Identity.reuse_rejected`, `Identity.fresh_account` |
| Same sector lookup, distinct sectors, independent issuers and exact response comparison | `Identity.shared_sector`, `Identity.different_sectors`, `Identity.issuer_separation`, `Identity.userInfo_exact` |
| Examples of a shared blog and social account, partner separation, invalid manifests, collisions and case-sensitive comparison | `Identity.Scenarios.common_identity`, `Identity.Scenarios.registration_examples`, `Identity.Scenarios.collisions`, `Identity.Scenarios.exact_case` |

### [Accounts](external-specification.md#account-lifecycle) · [Account.lean](../formal/Flint/Account.lean)

| Obligation | Lean theorems |
| --- | --- |
| Activation requires the verified email and first credential. Ordinary edits need reauthentication | `Account.pending_gate`, `Account.activation_requires_both`, `Account.edits_require_reauth` |
| Successful steps preserve the ID. Finite runs preserve role, nondecreasing epoch and the live-account key invariant | `Account.step_id`, `Account.run_invariants` |
| No administrator mailbox recovery, suspended recovery or transition out of deletion | `Account.admin_rejects_mail`, `Account.suspended_cannot_recover`, `Account.deleted_terminal` |
| Replacement changes the authorized key set. Old authority stays invalid after epoch advancement | `Account.recovery_revokes`, `Account.revoked_stays_revoked`, `Account.suspension_revokes`, `Account.deletion_revokes` |
| Examples of regular and administrator lifecycles and rejected edits | `Account.signup_recovery`, `Account.admin_lifecycle`, `Account.rejected_examples` |

### [Minimum user data](external-specification.md#minimum-user-data) · [UserData.lean](../formal/Flint/UserData.lean)

| Obligation | Lean theorems |
| --- | --- |
| Signup without a profile, sparse updates and removal of the final value | `UserData.activation_minimum`, `UserData.no_defaults`, `UserData.edit_exact`, `UserData.clear_last` |
| The retired account projection retains only its ID. An initial profile write and a concurrent deletion prepared against the same empty profile cannot both commit | `UserData.deletion_minimum`, `UserData.deletion_race` |
| Extra claims require current authority, granted scopes, client approval and applicable consent. Omit missing fields and all extra claims for openid alone | `UserData.current_authority`, `UserData.disclosure_requires_grant`, `UserData.absent_omitted`, `UserData.openid_only` |
| Examples of both independent writes being possible, consent withdrawal, and separate email and profile permissions | `UserData.retirement_example`, `UserData.profile_example`, `UserData.email_example` |

### [Runtime configuration](external-specification.md#runtime-configuration) · [Startup.lean](../formal/Flint/Startup.lean)

| Obligation | Lean theorems |
| --- | --- |
| Any argument prevents startup. With no arguments the model accepts exactly two present, positive session limits and preserves both values | `Startup.arguments_rejected`, `Startup.load_iff` |
| A reused session respects both deadlines set by the environment | `Startup.reuse_within_environment` |

### [Authentication](external-specification.md#authentication-and-disclosure) · [Session.lean](../formal/Flint/Session.lean) and [Flow.lean](../formal/Flint/Flow.lean)

| Obligation | Lean theorems |
| --- | --- |
| Silent requests never interact. Reuse implies approved scopes and claims, required consent, freshness and prompt compliance | `Session.silent_no_ui`, `Session.reuse_policy`, `Session.reuse_deadlines`, `Session.reauthentication_blocks_reuse` |
| With a sufficient retention deadline, routine rotation preserves a live token's verification key | `Session.rotation_keeps_live_key` |
| Stable ID token and UserInfo subjects. Wrong history or revoked accounts block session and UserInfo reuse, including after reinstatement | `Flow.userInfo_consistent`, `Flow.blocked`, `Flow.revoked_sso` |

### [Flashlight and single-use grants](external-specification.md#flashlight-persistence-contract) · [Apply.lean](../formal/Flint/Apply.lean) and [Exchange.lean](../formal/Flint/Exchange.lean)

| Obligation | Lean theorems |
| --- | --- |
| A successful guarded batch satisfies all preconditions and has the specified per-key effects. Stale, malformed or oversized batches reject | `Apply.committed`, `Apply.effect`, `Apply.stale_rejects`, `Apply.invalid_shape`, `Apply.over_budget` |
| Competing creation fails while a reservation is held. At most one successful delete in any finite schedule without reissuing that grant key | `Apply.single_reservation`, `Apply.at_most_once` |
| [Subject allocation](../formal/Flint/Allocation.lean) keeps both reservation indexes consistent with the ledger. Competing writes cannot take the same account-sector pair or subject | `Allocation.reserved`, `Allocation.preserves_ledger`, `Allocation.competing_write_rejected` |
| Only a matching action, purpose, live deadline and history permit consumption. Grant deletion and receipt creation agree. No second use | `Exchange.authorized`, `Exchange.invalid_grant`, `Exchange.grant_and_receipt`, `Exchange.no_replay` |
| Live authority, binding and observation checks for exchange, one winner at most, spent record and token created together, successful guarded revocation removes the token | `Exchange.valid_exchange`, `Exchange.stale_exchange`, `Exchange.second_exchange_fails`, `Exchange.exchange_records_origin`, `Exchange.replay_revoked` |
| Recovery joins the guarded update, epoch invalidation and permanent subject history. Receipt confirmation requires a matching request digest | `Exchange.recovery_identity`, `Exchange.confirmation_requires_match` |
| Examples of registration through recovery, replay revocation, invalid exchanges, stale credential replacement and a single-use confirmation | `Flow.Scenarios.registration_to_recovery`, `Flow.Scenarios.replay_response`, `Flow.Scenarios.invalid_exchanges`, `Flow.Scenarios.concurrent_recovery`, `Flow.Scenarios.confirmation_once` |

## Assumptions and remaining tests

- **Startup.** Lean receives the argument list after the executable and optional whole seconds from the environment. It assumes correct extraction and parsing. The [Go tests](../server/internal/config/config_test.go) cover the input syntax, representation bounds and diagnostics. Once the executable exists, test that invalid configuration exits before any network activity and that the server passes both limits to session evaluation.
- **User data.** `Account.State` tracks abstract lifecycle facts, including the former email label after deletion. `UserData.store` defines the logical account and profile fields allowed in storage. Separate non-reuse reservations survive. Edits assume validated inputs with clear actions normalized to absence. Disclosure assumes an authorized token and current records for the same issuer, account and client. The race proof isolates the account and profile operations. Test real encodings, guarded reads, erasure, log contents, cleanup deadlines and backup restore separately.
- **Identity.** Operators verify control and ownership continuity. A trusted parser and HTTPS client supply canonical hosts, exact redirects and validated manifest data. Cryptography supplies opaque candidates. The ledger is partial and can reject allocation. Fresh account IDs, credential reservations and retention of retired subjects are required, including across restore. Finite identifier space gives no guarantee of perpetual allocation.
- **Authentication.** Verified WebAuthn assertions, mailbox proofs, administrator authority, TLS, code secrets, S256 computation and clock readings enter the model as evidence. Scope resolution, consent records, browser and issuer bindings, enabled-client checks, nonce handling, token signatures and secure transport require implementation tests. UserInfo assumes a verified live token and its original sector. Abstract IDs and times use natural numbers. Check real representation bounds before conversion.
- **Storage.** The model projects guarded batches onto key presence and update times. It assumes Flashlight atomically serializes competing operations, preserves per-key time freshness through recreation and binds each observed value to its true key and time. The abstract server supplies the stamp and measured budgets. Index expansion, encoded bytes, durable operation digests, spent-code contents, enrollment evidence, audit and notification writes need integration tests. The model checks neither payload encoding nor the Go SDK, Flashlight or Hitch implementation.
- **Availability.** Replica attempts observe one shared history. The proofs bound successful state transitions. They do not guarantee a response, a scheduled retry, eventual revocation, delivery of email, or data availability. A safe restore requires fencing, independent reconciliation evidence and a fresh history. Verify the [release scenarios](external-specification.md#operations-and-release-acceptance) against the running system before launch.
