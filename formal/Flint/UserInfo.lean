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
  binding : Flow.Binding
  expiry : Nat
  idSub : String
  grant : Session.Request
  generation : Connection.Generation

abbrev Connections := String → Nat → Nat → Connection.State -- issuer, account, client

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
  connections : Connections

/-- An approval describes the client. Only the user's own consent record for
this client can supply consent, even for two clients sharing a subject. -/
def policy (v : View) (t : Token) : Session.Policy :=
  let a := v.approval v.issuer t.client
  let connection := v.connections v.issuer t.binding.id t.client
  ⟨a.scopes, a.claims, Connection.needsConfirmation connection, Connection.granted connection t.generation⟩

def subject (v : View) (t : Token) : Option String :=
  if v.issuer = t.issuer ∧ v.db (.token t.handle) = some t.version ∧
      Connection.active (v.connections v.issuer t.binding.id t.client) t.generation ∧
      Identity.active v.registry v.issuer t.client = true ∧
      "openid" ∈ t.grant.scopes ∧ "openid" ∈ (policy v t).approvedScopes ∧ "api" ∉ t.grant.scopes ∧
      Flow.userInfo v.ledger v.issuer v.account v.history v.now t.expiry t.binding =
        some t.idSub then some t.idSub
  else none

def extra (v : View) (t : Token) (c : Claim) : Option Value :=
  disclose (subject v t) v.account v.profile t.grant (policy v t) c

variable {v : View} {t : Token} {c : Claim} {value : Value} {sub : String}

theorem subject_authority (ok : subject v t = some sub) :
    sub = t.idSub ∧ v.issuer = t.issuer ∧ v.db (.token t.handle) = some t.version ∧
    Connection.active (v.connections v.issuer t.binding.id t.client) t.generation ∧
    Identity.active v.registry v.issuer t.client = true ∧
    "openid" ∈ t.grant.scopes ∧ "openid" ∈ (policy v t).approvedScopes ∧
    v.history = t.binding.history ∧ v.now < t.expiry ∧
    Account.accepts v.account t.binding.id t.binding.epoch ∧
    Identity.lookup v.ledger v.issuer t.binding.id = some sub := by
  unfold subject at ok
  split at ok
  · rename_i h
    obtain ⟨issuer, live, connected, client, grant, scope, _, reply⟩ := h
    cases ok
    simp [Flow.userInfo, Flow.current] at reply
    exact ⟨rfl, issuer, live, connected, client, grant, scope, reply.1.1.1, reply.1.2,
      reply.1.1.2, reply.2⟩
  · contradiction

/-- Distinct grants, connections, clients or redirect hosts may expose different
claims but all successful reads for this issuer and account agree. -/
theorem common_subject {later : View} {other : Token} {value : String}
    (first : subject v t = some sub) (second : subject later other = some value)
    (issuer : v.issuer = later.issuer) (account : t.binding.id = other.binding.id)
    (history : Identity.History v.ledger later.ledger) : sub = value := by
  obtain ⟨_, _, _, _, _, _, _, _, _, _, left⟩ := subject_authority first
  obtain ⟨_, _, _, _, _, _, _, _, _, _, right⟩ := subject_authority second
  rw [issuer, account] at left
  have stable := Identity.history_stable history (Identity.lookup_iff.mp left).1
  exact Option.some.inj (stable.symm.trans (Identity.lookup_iff.mp right).1)

/-- The common ID never substitutes for this client's own connection, even
when the same browser has authorized another client. -/
theorem unconnected {browser : Option Session.Browser} {authTime : Nat}
    (absent : (v.connections v.issuer t.binding.id t.client).connected = false) :
    Session.evaluate v.now (policy v t) t.grant browser ≠ .reuse authTime ∧
    subject v t = none ∧ extra v t c = none := by
  constructor
  · exact Session.unconnected_requires_consent (by simp [policy, Connection.needsConfirmation, absent])
  · simp [extra, subject, disclose, Connection.active, absent]

theorem claim_mapping (claim : Claim) :
    Session.claimScope claim.name = some claim.scope := by
  cases claim with
  | profile f => cases f <;> rfl
  | _ => rfl

theorem api_excluded (api : "api" ∈ t.grant.scopes) (claim : Claim) :
    subject v t = none ∧ extra v t claim = none := by
  simp [subject, extra, disclose, api]

theorem retired_name_excluded (claim : Claim) : claim.name ≠ "preferred_username" := by
  intro retired
  have scope := claim_mapping claim
  rw [retired] at scope
  contradiction

theorem exact_consent (ok : extra v t c = some value) :
    subject v t = some t.idSub ∧ c.scope ∈ t.grant.scopes ∧ c.name ∈ t.grant.personal ∧
    c.name ∈ Connection.granted (v.connections t.issuer t.binding.id t.client) t.generation := by
  obtain ⟨present, _, _, _, scope, _, name, _, permission⟩ :=
    disclosure_requires_grant ok
  obtain ⟨s, found⟩ := Option.isSome_iff_exists.mp present
  obtain ⟨rfl, issuer, _⟩ := subject_authority found
  refine ⟨found, scope, name, ?_⟩
  rw [← issuer]
  simpa [policy] using permission

theorem other_consents_irrelevant (other : Connections)
    (same : other v.issuer t.binding.id t.client = v.connections v.issuer t.binding.id t.client) :
    extra { v with connections := other } t c = extra v t c := by
  simp [extra, subject, policy, same]
  congr 2

theorem replay_blocks_userInfo {before : Apply.DB} {s : Exchange.Spent}
    {version : Nat} {r : Exchange.AttemptContext}
    (revoked : Exchange.revoke before s version r = some v.db)
    (derived : t.handle = s.token) (claim : Claim) :
    subject v t = none ∧ extra v t claim = none := by
  have gone := (Exchange.replay_revoked revoked).2.2.2
  simp [extra, subject, derived, gone, disclose]

namespace Scenarios

private def issued : Token :=
  ⟨88, 30, "https://id.example", 2, ⟨1, 7, 0⟩, 300, "X7",
    { scopes := ["openid", "email"], personal := ["email"] }, ⟨1, 1⟩⟩

private def current : View where
  issuer := issued.issuer
  history := 1
  now := 120
  db := fun
    | .token 88 => some 30
    | .token 89 => some 31
    | .account 7 => some 10
    | .client 2 | .client 3 => some 5
    | .subject 7 | .owner "X7" => some 20
    | _ => none
  registry := fun _ client => if client = 2 ∨ client = 3 then
    some ⟨[if client = 2 then Identity.Scenarios.blog else Identity.Scenarios.social], true⟩ else none
  ledger := (Identity.allocate Identity.empty issued.issuer 7 "X7").getD Identity.empty
  account := Flow.Scenarios.active
  profile := empty
  approval := fun _ _ => ⟨["openid", "email"], ["email"], true⟩
  connections := fun i a client => Connection.connect Connection.initial
    (if i = issued.issuer ∧ a = 7 ∧ client = 2 then ["email"] else [])

theorem independent_client_permissions :
    let second := { issued with handle := 89, version := 31, client := 3 }
    subject current issued = some "X7" ∧ subject current second = some "X7" ∧
    extra current issued .email = some (.mailbox 3) ∧ extra current second .email = none ∧
    extra { current with connections := fun _ _ _ => Connection.initial } issued .email = none := by decide

theorem changed_policy :
    let original := current.connections issued.issuer 7 2
    let withdrawn := { current with connections := fun _ _ _ => Connection.withdraw original }
    let trusted := { withdrawn with
      approval := fun _ _ => ⟨["openid", "email"], ["email"], false⟩ }
    let connected := Connection.connect (Connection.withdraw original) ["email"]
    let renewed := { trusted with connections := fun _ _ _ => connected }
    let disconnected := { current with connections := fun _ _ _ => Connection.disconnect original }
    subject trusted issued = some "X7" ∧ extra trusted issued .email = none ∧
    extra withdrawn issued .email = none ∧ extra renewed issued .email = none ∧
    extra renewed { issued with generation := ⟨1, 2⟩ } .email = some (.mailbox 3) ∧
    subject disconnected issued = none ∧ subject current { issued with generation := ⟨0, 0⟩ } = none := by decide

/-- The decoded token payload is supplied by the adapter. Its presence and
version come from the exchange and replay commits in this trace. -/
theorem exchange_then_replay :
    (do
      let (allocated, ledger) ← Allocation.reserve issued.issuer Flow.Scenarios.start Identity.empty
        ⟨7, 10, 2, 5, issued.idSub, 22⟩ 20 Flow.Scenarios.req.budget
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
    subject current { issued with client := 4 } = none ∧
    subject current { issued with idSub := "x7" } = none ∧
    subject { current with ledger := { current.ledger with reserved := fun _ _ => none } } issued = none ∧
    subject { current with now := issued.expiry } issued = none ∧
    subject { current with history := 2 } issued = none := by decide

end Scenarios
end Flint.UserInfo
