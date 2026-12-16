import Flint.UserInfo

/-!
One issuer and one exact client ID. The operator supplies verified ownership
evidence. The outer transaction verifies the administrator and consumes a
fresh proof. Versions, epochs and fingerprints are decoded from the guarded
policy record. A Boolean result models release of a newly generated secret.
The persistent client projection and public inventory contain no raw secret.
-/
namespace Flint.ClientAdmin

inductive Method where
  | basic | privateJWT
  deriving DecidableEq

structure Client where
  sector : String
  owner : String
  method : Method
  enabled : Bool
  version : Nat
  epoch : Nat
  deriving DecidableEq

/-- Ownership includes disabled members of the same sector. -/
def create (authorized : Bool) (existing : Option Client) (owners : String → Option String)
    (r : Identity.Registration) (owner : String) (method : Method) : Option (Client × Bool) :=
  if authorized = true ∧ existing = none ∧ owner ≠ "" ∧
      Identity.register none r = some r.sector ∧
      (owners r.sector = none ∨ owners r.sector = some owner) then
    some (⟨r.sector, owner, method, true, 1, 0⟩, decide (method = .basic))
  else none

theorem create_admission {authorized : Bool} {existing : Option Client}
    {owners : String → Option String} {r : Identity.Registration} {owner : String}
    {method : Method} {c : Client} {reveal : Bool}
    (ok : create authorized existing owners r owner method = some (c, reveal)) :
    authorized = true ∧ existing = none ∧ r.approved = true ∧
    c.sector = r.sector ∧ c.owner = owner ∧ owner ≠ "" ∧
    (owners c.sector = none ∨ owners c.sector = some owner) ∧
    c.enabled = true ∧ c.version = 1 ∧ c.epoch = 0 ∧
    (reveal = true ↔ method = .basic) := by
  unfold create at ok
  split at ok
  · rename_i valid
    obtain ⟨auth, absent, named, registered, controlled⟩ := valid
    cases ok
    simp [auth, absent, named, controlled, (Identity.registration_policy registered).1]
  · contradiction

inductive Action where
  | edit (r : Identity.Registration) (owner : String) (method : Method)
  | disable | enable (evidence : Bool) | revoke | rotate

def allowed (c : Client) : Action → Bool
  | .edit r owner _ => decide (owner = c.owner ∧
      Identity.register (some c.sector) r = some c.sector)
  | .disable => c.enabled
  | .enable evidence => !c.enabled && evidence
  | .revoke => true
  | .rotate => decide (c.method = .basic)

def invalidates : Action → Bool
  | .disable | .revoke => true
  | _ => false

def changesSecret (c : Client) : Action → Bool
  | .rotate => true
  | .edit _ _ .basic => decide (c.method = .privateJWT)
  | _ => false

def step (c : Client) (authorized : Bool) (expected : Nat) (a : Action) : Option (Client × Bool) :=
  if authorized = true ∧ expected = c.version ∧ allowed c a = true then
    let enabled := match a with
      | .disable => false
      | .enable _ => true
      | _ => c.enabled
    let method := match a with
      | .edit _ _ m => m
      | _ => c.method
    let epoch := if invalidates a then c.epoch + 1 else c.epoch
    some ({c with enabled, method, version := c.version + 1, epoch}, changesSecret c a)
  else none

variable {c d later : Client} {authorized reveal : Bool} {n : Nat} {a : Action}

theorem guarded_change (ok : step c authorized n a = some (d, reveal)) :
    authorized = true ∧ n = c.version ∧ allowed c a = true ∧
    d.sector = c.sector ∧ d.owner = c.owner ∧ d.version = c.version + 1 ∧
    d.epoch = (if invalidates a then c.epoch + 1 else c.epoch) ∧
    reveal = changesSecret c a := by
  unfold step at ok
  split at ok
  · rename_i h
    cases ok
    simp [h]
  · contradiction

theorem edit_approval {r : Identity.Registration} {owner : String} {m : Method}
    (ok : step c authorized n (.edit r owner m) = some (d, reveal)) :
    r.approved = true ∧ r.sector = c.sector ∧ owner = c.owner ∧
    d.enabled = c.enabled ∧ d.epoch = c.epoch ∧
    (reveal = true ↔ c.method = .privateJWT ∧ m = .basic) := by
  have checked := (guarded_change ok).2.2.1
  simp [allowed] at checked
  have valid := Identity.registration_policy checked.2
  unfold step at ok
  split at ok
  · cases ok
    cases m <;> simp_all [invalidates, changesSecret]
  · contradiction

/-- Any finite suffix of committed edits for this client, including toggles. -/
inductive History (start : Client) : Client → Prop where
  | same : History start start
  | append {mid next : Client} {a n reveal} :
    History start mid → step mid true n a = some (next, reveal) → History start next

theorem monotone_history (h : History c later) :
    later.sector = c.sector ∧ later.owner = c.owner ∧
    c.version ≤ later.version ∧ c.epoch ≤ later.epoch := by
  induction h with
  | same => simp
  | append _ ok ih =>
    obtain ⟨_, _, _, sector, owner, version, epoch, _⟩ := guarded_change ok
    rw [sector, owner, version, epoch]
    split <;> exact ⟨ih.1, ih.2.1, by omega, by omega⟩

theorem stale_retry (ok : step c authorized n a = some (d, reveal))
    (h : History d later) (request : Action) :
    step later true n request = none := by
  obtain ⟨_, expected, _, _, _, version, _⟩ := guarded_change ok
  have le := (monotone_history h).2.2.1
  have stale : n ≠ later.version := by omega
  simp [step, stale]

theorem rotate_once (ok : step c authorized n .rotate = some (d, reveal))
    (h : History d later) :
    c.method = .basic ∧ reveal = true ∧ step later true n .rotate = none := by
  obtain ⟨_, _, valid, _, _, _, _, value⟩ := guarded_change ok
  exact ⟨by simpa [allowed] using valid, value, stale_retry ok h .rotate⟩

/-- The checked registration version is also the one bound to the pending
flow or code. A prior code cannot exchange after any committed change. -/
theorem stale_code {code : Exchange.Code} {db : Apply.DB}
    (ok : step c authorized n a = some (d, reveal)) (h : History d later)
    (issued : code.clientVersion = c.version)
    (current : db (.client code.client) = some later.version)
    (r : Exchange.AttemptContext) (e : Exchange.Evidence) :
    Exchange.exchange db code r e = none := by
  apply Option.eq_none_iff_forall_not_mem.mpr
  intro next success
  have observed := (Exchange.valid_exchange success).2.2.2.2.1
  have changed := (guarded_change ok).2.2.2.2.2.1
  have advanced := (monotone_history h).2.2.1
  have same := Option.some.inj (current.symm.trans observed)
  omega

/-- The current client and epoch are read under the same issuer/client guard
as the UserInfo view. The token epoch was frozen at authorization. -/
def subject (row : Client) (epoch : Nat) (v : UserInfo.View) (t : UserInfo.Token) : Option String :=
  if row.enabled ∧ row.sector = t.sector ∧ epoch = row.epoch then UserInfo.subject v t else none

def extra (row : Client) (epoch : Nat) (v : UserInfo.View) (t : UserInfo.Token)
    (claim : UserData.Claim) : Option UserData.Value :=
  if row.enabled ∧ row.sector = t.sector ∧ epoch = row.epoch then UserInfo.extra v t claim else none

theorem permanent_revocation (ok : step c authorized n a = some (d, reveal))
    (revoked : invalidates a = true) (h : History d later)
    (v : UserInfo.View) (t : UserInfo.Token) (claim : UserData.Claim) :
    subject later c.epoch v t = none ∧ extra later c.epoch v t claim = none := by
  obtain ⟨_, _, _, _, _, _, advanced, _⟩ := guarded_change ok
  have le := (monotone_history h).2.2.2
  simp [revoked] at advanced
  have stale : c.epoch ≠ later.epoch := by omega
  simp [subject, extra, stale]

theorem frozen_disclosure {epoch : Nat} {v : UserInfo.View} {t : UserInfo.Token}
    {claim : UserData.Claim} {value : UserData.Value}
    (ok : extra c epoch v t claim = some value) :
    c.enabled = true ∧ epoch = c.epoch ∧ subject c epoch v t = some t.idSub ∧
    claim.scope ∈ t.grant.scopes ∧ claim.name ∈ t.grant.personal ∧
    claim.scope ∈ (UserInfo.policy v t).approvedScopes ∧
    claim.name ∈ (UserInfo.policy v t).approvedClaims ∧
    (t.consentRequired = true ∨ (v.approval t.issuer t.client).thirdParty = true →
      claim.name ∈ v.consents t.issuer t.binding.id t.client) := by
  unfold extra at ok
  split at ok
  · rename_i valid
    obtain ⟨same, scope, name, consent⟩ := UserInfo.exact_consent ok
    obtain ⟨_, _, _, _, _, grantedScope, _, grantedClaim, _⟩ :=
      UserData.disclosure_requires_grant ok
    exact ⟨valid.1, valid.2.2, by simpa [subject, valid] using same, scope, name,
      grantedScope, grantedClaim, consent⟩
  · contradiction

/-- A managed row pins either the original file entry or its absence.
A global file fingerprint also covers the entries of other clients. -/
structure Source where
  revision : Nat
  fingerprint : Nat
  row : Option Nat

def reload (base incoming : Source) (live : Client) : Option Client :=
  if base.row = incoming.row ∧
      (base.revision < incoming.revision ∨
        base.revision = incoming.revision ∧ base.fingerprint = incoming.fingerprint)
  then some live else none

theorem managed_reload (base incoming : Source) (live result : Client) :
    reload base incoming live = some result ↔
      base.row = incoming.row ∧ base.revision ≤ incoming.revision ∧
      (base.revision = incoming.revision → base.fingerprint = incoming.fingerprint) ∧
      result = live := by
  unfold reload
  split <;> grind

theorem examples :
    let c : Client := ⟨"group.example", "owner", .basic, true, 4, 7⟩
    let off := {c with enabled := false, version := 5, epoch := 8}
    let on := {off with enabled := true, version := 6}
    step c false 4 .rotate = none ∧ step c true 4 .rotate = some ({c with version := 5}, true) ∧
    step c true 4 .disable = some (off, false) ∧ step off true 5 (.enable false) = none ∧
    step off true 5 (.enable true) = some (on, false) ∧
    step on true 6 .revoke = some ({on with version := 7, epoch := 9}, false) := by decide

end Flint.ClientAdmin
