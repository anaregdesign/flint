import Flint.UserData

/-!
Join the live token, client registration, subject ledger and present consent.
View is one guarded read for a token lookup in the configured issuer. The
token and account payloads are those of the checked keys. Failure to read or
validate a dependency aborts the operation before this decision.
-/
namespace Flint.UserInfo
open UserData

structure Token where
  handle : Nat
  version : Nat
  issuer : String
  client : Nat
  sector : String
  binding : Flow.Binding
  expiry : Nat
  idSub : String
  grant : Session.Request
  consentRequired : Bool

abbrev Consents := String → Nat → Nat → List String -- issuer, account, client

structure Approval where
  scopes : List String
  claims : List String
  thirdParty : Bool

structure View where
  issuer : String
  history : Nat
  now : Nat
  db : Apply.DB
  registry : Identity.Registry
  ledger : Identity.Ledger
  account : Account.State
  profile : Profile
  approval : String → Nat → Approval
  consents : Consents

/-- An approval describes the client. Only the user's own consent record for
this client can supply consent, even for two clients in the same sector. -/
def policy (v : View) (t : Token) : Session.Policy :=
  let a := v.approval v.issuer t.client
  ⟨a.scopes, a.claims, t.consentRequired || a.thirdParty,
    v.consents v.issuer t.binding.id t.client⟩

def subject (v : View) (t : Token) : Option String :=
  if v.issuer = t.issuer ∧ v.db (.token t.handle) = some t.version ∧
      Identity.activeSector v.registry v.issuer t.client = some t.sector ∧
      "openid" ∈ t.grant.scopes ∧ "openid" ∈ (policy v t).approvedScopes ∧
      Flow.userInfo v.ledger v.issuer t.sector v.account v.history v.now t.expiry t.binding =
        some t.idSub then some t.idSub
  else none

def extra (v : View) (t : Token) (c : Claim) : Option Value :=
  disclose (subject v t) v.account v.profile t.grant (policy v t) c

variable {v : View} {t : Token} {c : Claim} {value : Value} {sub : String}

theorem subject_authority (ok : subject v t = some sub) :
    sub = t.idSub ∧ v.issuer = t.issuer ∧ v.db (.token t.handle) = some t.version ∧
    Identity.activeSector v.registry v.issuer t.client = some t.sector ∧
    "openid" ∈ t.grant.scopes ∧ "openid" ∈ (policy v t).approvedScopes ∧
    v.history = t.binding.history ∧ v.now < t.expiry ∧
    Account.accepts v.account t.binding.id t.binding.epoch ∧
    v.ledger.byKey v.issuer t.binding.id t.sector = some sub := by
  unfold subject at ok
  split at ok
  · rename_i h
    obtain ⟨issuer, live, client, grant, scope, reply⟩ := h
    cases ok
    simp [Flow.userInfo, Flow.current] at reply
    exact ⟨rfl, issuer, live, client, grant, scope, reply.1.1.1, reply.1.2,
      reply.1.1.2, reply.2⟩
  · contradiction

theorem claim_mapping (claim : Claim) :
    Session.claimScope claim.name = some claim.scope := by
  cases claim with
  | profile f => cases f <;> rfl
  | _ => rfl

theorem retired_name_excluded (claim : Claim) : claim.name ≠ "preferred_username" := by
  intro retired
  have scope := claim_mapping claim
  rw [retired] at scope
  contradiction

theorem exact_consent (ok : extra v t c = some value) :
    subject v t = some t.idSub ∧ c.scope ∈ t.grant.scopes ∧ c.name ∈ t.grant.personal ∧
    (t.consentRequired = true ∨ (v.approval t.issuer t.client).thirdParty = true →
      c.name ∈ v.consents t.issuer t.binding.id t.client) := by
  obtain ⟨present, _, _, _, scope, _, name, _, permission⟩ :=
    disclosure_requires_grant ok
  obtain ⟨s, found⟩ := Option.isSome_iff_exists.mp present
  obtain ⟨rfl, issuer, _⟩ := subject_authority found
  refine ⟨found, scope, name, ?_⟩
  rw [← issuer]
  simpa [policy] using permission

theorem other_consents_irrelevant (other : Consents)
    (same : other v.issuer t.binding.id t.client = v.consents v.issuer t.binding.id t.client) :
    extra { v with consents := other } t c = extra v t c := by
  have unchanged : subject { v with consents := other } t = subject v t := rfl
  simp [extra, unchanged, policy, same]

theorem replay_blocks_userInfo {before : Apply.DB} {s : Exchange.Spent}
    {version : Nat} {r : Exchange.AttemptContext}
    (revoked : Exchange.revoke before s version r = some v.db)
    (derived : t.handle = s.token) (claim : Claim) :
    subject v t = none ∧ extra v t claim = none := by
  have gone := (Exchange.replay_revoked revoked).2.2.2
  simp [extra, subject, derived, gone, disclose]

namespace Scenarios

private def issued : Token :=
  ⟨88, 30, "https://id.example", 2, "group.example", ⟨1, 7, 0⟩, 300, "X7",
    { scopes := ["openid", "email"], personal := ["email"] }, true⟩

private def current : View where
  issuer := issued.issuer
  history := 1
  now := 120
  db := fun
    | .token 88 => some 30
    | .token 89 => some 31
    | .account 7 => some 10
    | .client 2 | .client 3 => some 5
    | .subject 7 "group.example" | .owner "X7" => some 20
    | _ => none
  registry := fun _ client => if client = 2 ∨ client = 3 then
    some ⟨"group.example", ["https://group.example/cb"], true⟩ else none
  ledger := (Identity.allocate Identity.empty issued.issuer 7 issued.sector "X7").getD Identity.empty
  account := Flow.Scenarios.active
  profile := empty
  approval := fun _ _ => ⟨["openid", "email"], ["email"], true⟩
  consents := fun i a client => if i = issued.issuer ∧ a = 7 ∧ client = 2 then ["email"] else []

theorem shared_sector_permissions :
    let second := { issued with handle := 89, version := 31, client := 3 }
    subject current issued = some "X7" ∧ subject current second = some "X7" ∧
    extra current issued .email = some (.mailbox 3) ∧ extra current second .email = none ∧
    extra { current with consents := fun _ _ _ => [] } issued .email = none := by decide

theorem changed_policy :
    let withdrawn := { current with consents := fun _ _ _ => [] }
    let trusted := { withdrawn with
      approval := fun _ _ => ⟨["openid", "email"], ["email"], false⟩ }
    extra trusted issued .email = none ∧
    extra withdrawn { issued with consentRequired := false } .email = none ∧
    extra trusted { issued with consentRequired := false } .email = some (.mailbox 3) := by decide

/-- The decoded token payload is supplied by the adapter. Its presence and
version come from the exchange and replay commits in this trace. -/
theorem exchange_then_replay :
    (do
      let (allocated, ledger) ← Allocation.reserve issued.issuer Flow.Scenarios.start Identity.empty
        ⟨7, 10, 2, 5, issued.sector, issued.idSub, 22⟩ 20 Flow.Scenarios.req.budget
      let code := Flow.Scenarios.code
      let db ← Exchange.exchange allocated code Flow.Scenarios.req Flow.Scenarios.evidence
      let live := { current with db, ledger }
      let replay := { Flow.Scenarios.req with now := 130, operation := 25, stamp := 32 }
      let revoked ← Exchange.revoke db ⟨code, 30, issued.handle⟩ issued.version replay
      let after := { live with db := revoked, now := 131 }
      return (subject live issued, extra live issued .email,
        subject after issued, extra after issued .email)) =
      some (some "X7", some (.mailbox 3), none, none) := by decide

theorem invalid_contexts :
    let disabled := Identity.disable current.registry issued.issuer issued.client
    subject { current with registry := disabled } issued = none ∧
    subject current { issued with version := 29 } = none ∧
    subject current { issued with issuer := "https://other.example" } = none ∧
    subject current { issued with sector := "other.example" } = none ∧
    subject current { issued with idSub := "x7" } = none ∧
    subject { current with now := issued.expiry } issued = none ∧
    subject { current with history := 2 } issued = none := by decide

end Scenarios
end Flint.UserInfo
