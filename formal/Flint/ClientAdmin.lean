import Flint.UserInfo

/-!
One issuer and one exact client ID. Authorization represents the authenticated
operator or the current session and consumed passkey proof. The account is
taken from that session. URI validation, random generation, inventory counts
and serialized byte size are inputs checked under the policy guard. A true
result marks a staged secret. Only a confirmed commit allows its delivery.
-/
namespace Flint.ClientAdmin

inductive Method where
  | basic | privateJWT
  deriving DecidableEq

inductive Owner where
  | operator (label : String)
  | account (id : Identity.Account)
  deriving DecidableEq

inductive Actor where
  | operator
  | account (id : Identity.Account)
  deriving DecidableEq

structure Client where
  owner : Owner
  method : Method
  enabled : Bool
  version : Nat
  epoch : Nat
  deriving DecidableEq

/-- The actor selects the registration interface. The self-service interface
has no fields for a client ID, credentials, claims or privileged options. -/
inductive Request where
  | operator (r : Identity.Registration) (label : String) (method : Method)
  | self (uri : String) (validated : Bool)

structure Budget where
  owned : Nat
  total : Nat
  bytes : Nat

def create (actor : Actor) (authorized : Bool) (existing : Option Client)
    (req : Request) (b : Budget) : Option (Client × Bool) :=
  if authorized = true ∧ existing = none then
    match actor, req with
    | .operator, .operator r label m =>
      if label ≠ "" ∧ Identity.register r then
        some (⟨.operator label, m, true, 1, 0⟩, decide (m = .basic))
      else none
    | .account id, .self uri validated =>
      if Identity.register ⟨[uri], validated, "public"⟩ ∧
          b.owned < 5 ∧ b.total < 64 ∧ b.bytes ≤ 131072 then
        some (⟨.account id, .basic, true, 1, 0⟩, true)
      else none
    | _, _ => none
  else none

variable {c d later : Client} {actor : Actor} {authorized reveal : Bool}
  {n id : Nat} {existing : Option Client} {b : Budget}

theorem create_admission {r : Identity.Registration} {label : String} {m : Method}
    (ok : create .operator authorized existing (.operator r label m) b = some (c, reveal)) :
    authorized = true ∧ existing = none ∧ r.approved = true ∧ label ≠ "" ∧
    c = ⟨.operator label, m, true, 1, 0⟩ ∧ (reveal = true ↔ m = .basic) := by
  simp [create] at ok
  have valid := Identity.registration_policy ok.2.1.2
  grind

theorem self_admission {req : Request}
    (ok : create (.account id) authorized existing req b = some (c, reveal)) :
    authorized = true ∧ existing = none ∧ (∃ uri, req = .self uri true) ∧
    b.owned < 5 ∧ b.total < 64 ∧ b.bytes ≤ 131072 ∧
    c = ⟨.account id, .basic, true, 1, 0⟩ ∧ reveal = true := by
  cases req <;> simp [create, Identity.register] at ok ⊢ <;> grind

def visible (c : Client) (actor : Actor) : Bool :=
  match actor with
  | .operator => true
  | .account account => decide (c.owner = .account account)

inductive Action where
  | edit (r : Identity.Registration) (label : String) (method : Method)
  | disable | enable (ownerActive : Bool) | revoke | rotate

def allowed (c : Client) (actor : Actor) (a : Action) : Bool :=
  visible c actor && match a with
  | .edit r label _ => decide (c.owner = .operator label) && Identity.register r
  | .disable => c.enabled
  | .enable active => decide (actor = .operator) && !c.enabled && active
  | .revoke => true
  | .rotate => decide (c.method = .basic) && match c.owner with
    | .operator _ => true
    | .account owner => decide (actor = .account owner) && c.enabled

def invalidates (c : Client) : Action → Bool
  | .disable | .revoke => true
  | .rotate => match c.owner with
    | .account _ => true
    | .operator _ => false
  | _ => false

def changesSecret (c : Client) : Action → Bool
  | .rotate => true
  | .edit _ _ .basic => decide (c.method = .privateJWT)
  | _ => false

def step (c : Client) (actor : Actor) (authorized : Bool) (expected : Nat)
    (a : Action) : Option (Client × Bool) :=
  if authorized = true ∧ expected = c.version ∧ allowed c actor a = true then
    let enabled := match a with
      | .disable => false
      | .enable _ => true
      | _ => c.enabled
    let method := match a with
      | .edit _ _ m => m
      | _ => c.method
    let epoch := if invalidates c a then c.epoch + 1 else c.epoch
    some ({c with enabled, method, version := c.version + 1, epoch}, changesSecret c a)
  else none

variable {a : Action}

theorem guarded_change (ok : step c actor authorized n a = some (d, reveal)) :
    authorized = true ∧ n = c.version ∧ allowed c actor a = true ∧
    d.owner = c.owner ∧ d.version = c.version + 1 ∧
    d.epoch = (if invalidates c a then c.epoch + 1 else c.epoch) ∧
    reveal = changesSecret c a := by
  unfold step at ok
  split at ok
  · rename_i h
    cases ok
    simp [h]
  · contradiction

theorem edit_approval {r : Identity.Registration} {label : String} {m : Method}
    (ok : step c actor authorized n (.edit r label m) = some (d, reveal)) :
    actor = .operator ∧ r.approved = true ∧ c.owner = .operator label ∧
    d.enabled = c.enabled ∧ d.epoch = c.epoch ∧
    (reveal = true ↔ c.method = .privateJWT ∧ m = .basic) := by
  have checked := (guarded_change ok).2.2.1
  simp [allowed] at checked
  have valid := Identity.registration_policy checked.2.2
  unfold step at ok
  split at ok
  · cases ok
    cases actor <;> cases m <;> simp_all [invalidates, changesSecret, visible] <;> grind
  · contradiction

theorem owner_isolation (other : c.owner ≠ .account id) :
    visible c (.account id) = false ∧ step c (.account id) authorized n a = none := by
  simp [step, allowed, visible, other]

theorem self_actions (ok : step c (.account id) authorized n a = some (d, reveal)) :
    c.owner = .account id ∧ d.owner = .account id ∧
    (a = .disable ∨ a = .revoke ∨ a = .rotate) ∧
    d.epoch = c.epoch + 1 ∧ (reveal = true ↔ a = .rotate) ∧
    (reveal = true → c.enabled = true) := by
  have owned : c.owner = .account id := by
    apply Classical.byContradiction
    intro other
    rw [(owner_isolation other).2] at ok
    contradiction
  obtain ⟨_, _, valid, owner, _, epoch, value⟩ := guarded_change ok
  cases a <;> simp_all [allowed, invalidates, changesSecret]

theorem self_moderation {owner : Nat} (self : c.owner = .account owner)
    (ok : step c .operator authorized n a = some (d, reveal)) :
    (a = .disable ∨ a = .revoke ∨ a = .enable true) ∧ reveal = false := by
  obtain ⟨_, _, valid, _, _, _, value⟩ := guarded_change ok
  cases a <;> simp_all [allowed, changesSecret]

/-- No response secret from an absent result, rejection, uncertain or late
commit. Read views contain no bytes from which the secret can be recovered. -/
def deliver (confirmed : Bool) (staged : Option (Client × Bool)) : Bool :=
  confirmed && staged.any Prod.snd

theorem confirmed_only {confirmed : Bool} {staged : Option (Client × Bool)} :
    deliver confirmed staged = true ↔ confirmed = true ∧ ∃ row, staged = some (row, true) := by
  cases staged with
  | none => simp [deliver]
  | some pair => cases pair; simp [deliver]

inductive History (start : Client) : Client → Prop where
  | same : History start start
  | append {mid next : Client} {actor a n reveal} :
    History start mid → step mid actor true n a = some (next, reveal) → History start next

theorem monotone_history (h : History c later) :
    later.owner = c.owner ∧ c.version ≤ later.version ∧ c.epoch ≤ later.epoch := by
  induction h with
  | same => simp
  | append _ ok ih =>
    obtain ⟨_, _, _, owner, version, epoch, _⟩ := guarded_change ok
    rw [owner, version, epoch]
    split <;> exact ⟨ih.1, by omega, by omega⟩

/-- Registration permissions are fixed for a self-service client. The
operator's configuration only applies to operator-owned clients. -/
structure Permissions where
  scopes : List String
  claims : List String
  firstParty : Bool
  extensions : Bool
  deriving DecidableEq

def permissions (row : Client) (configured : Permissions) : Permissions :=
  match row.owner with
  | .operator _ => configured
  | .account _ => ⟨["openid"], [], false, false⟩

theorem self_history {req : Request}
    (created : create (.account id) authorized existing req b = some (c, reveal))
    (h : History c later) (configured : Permissions) :
    later.owner = .account id ∧ later.method = .basic ∧
    permissions later configured = ⟨["openid"], [], false, false⟩ := by
  obtain ⟨_, _, _, _, _, _, start, _⟩ := self_admission created
  induction h with
  | same => simp [start, permissions]
  | append _ ok ih =>
    unfold step at ok
    split at ok
    · rename_i valid
      cases ok
      rename_i actor a n _
      cases a <;> simp_all [allowed, permissions]
    · contradiction

/-- Account suspension or deletion visits every registration in the guarded
policy. Already disabled clients and clients of other owners are preserved. -/
def deactivate (id : Nat) (c : Client) : Client :=
  if c.owner = .account id ∧ c.enabled then
    {c with enabled := false, version := c.version + 1, epoch := c.epoch + 1}
  else c

theorem owner_deactivation :
    (c.owner = .account id → (deactivate id c).enabled = false) ∧
    (c.owner ≠ .account id → deactivate id c = c) ∧
    (deactivate id c ≠ c →
      step c .operator true c.version .disable = some (deactivate id c, false)) := by
  unfold deactivate
  split <;> simp_all [step, allowed, visible, invalidates, changesSecret] <;> grind

theorem stale_retry (ok : step c actor authorized n a = some (d, reveal))
    (h : History d later) (who : Actor) (request : Action) :
    step later who true n request = none := by
  obtain ⟨_, expected, _, _, version, _⟩ := guarded_change ok
  have le := (monotone_history h).2.1
  have stale : n ≠ later.version := by omega
  simp [step, stale]

theorem rotate_once (ok : step c actor authorized n .rotate = some (d, reveal))
    (h : History d later) :
    c.method = .basic ∧ reveal = true ∧ step later actor true n .rotate = none := by
  obtain ⟨_, _, valid, _, _, _, value⟩ := guarded_change ok
  simp [allowed] at valid
  exact ⟨valid.2.1, value, stale_retry ok h actor .rotate⟩

/-- The checked registration version is also the one bound to the pending
flow or code. A prior code cannot exchange after any committed change. -/
theorem stale_code {code : Exchange.Code} {db : Apply.DB}
    (ok : step c actor authorized n a = some (d, reveal)) (h : History d later)
    (issued : code.clientVersion = c.version)
    (current : db (.client code.client) = some later.version)
    (r : Exchange.AttemptContext) (e : Exchange.Evidence) :
    Exchange.exchange db code r e = none := by
  apply Option.eq_none_iff_forall_not_mem.mpr
  intro next success
  have observed := (Exchange.valid_exchange success).2.2.2.2.1
  have changed := (guarded_change ok).2.2.2.2.1
  have advanced := (monotone_history h).2.1
  have same := Option.some.inj (current.symm.trans observed)
  omega

/-- The current client and epoch are read under the same issuer/client guard
as the UserInfo view. The token epoch was frozen at authorization. -/
def subject (row : Client) (epoch : Nat) (v : UserInfo.View) (t : UserInfo.Token) : Option String :=
  if row.enabled ∧ epoch = row.epoch then UserInfo.subject v t else none

def extra (row : Client) (epoch : Nat) (v : UserInfo.View) (t : UserInfo.Token)
    (claim : UserData.Claim) : Option UserData.Value :=
  if row.enabled ∧ epoch = row.epoch then UserInfo.extra v t claim else none

theorem permanent_revocation (ok : step c actor authorized n a = some (d, reveal))
    (revoked : invalidates c a = true) (h : History d later)
    (v : UserInfo.View) (t : UserInfo.Token) (claim : UserData.Claim) :
    subject later c.epoch v t = none ∧ extra later c.epoch v t claim = none := by
  obtain ⟨_, _, _, _, _, advanced, _⟩ := guarded_change ok
  have le := (monotone_history h).2.2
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
    claim.name ∈ Connection.granted (v.connections t.issuer t.binding.id t.client) t.generation := by
  unfold extra at ok
  split at ok
  · rename_i valid
    obtain ⟨same, scope, name, consent⟩ := UserInfo.exact_consent ok
    obtain ⟨_, _, _, _, _, grantedScope, _, grantedClaim, _⟩ :=
      UserData.disclosure_requires_grant ok
    exact ⟨valid.1, valid.2, by simpa [subject, valid] using same, scope, name,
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
    let c : Client := ⟨.account 3, .basic, true, 1, 0⟩
    let off := {c with enabled := false, version := 2, epoch := 1}
    let on := {off with enabled := true, version := 3}
    create (.account 3) true none (.self "https://app.example/cb" true) ⟨4, 63, 131072⟩ =
      some (c, true) ∧
    create (.account 3) true none (.self "https://app.example/cb" true) ⟨5, 63, 1⟩ = none ∧
    step c (.account 3) false 1 .rotate = none ∧ step c (.account 4) true 1 .rotate = none ∧
    step c (.account 3) true 1 .rotate = some ({c with version := 2, epoch := 1}, true) ∧
    step c (.account 3) true 1 .disable = some (off, false) ∧
    step off (.account 3) true 2 (.enable true) = none ∧
    step off (.account 3) true 2 .rotate = none ∧
    step off .operator true 2 (.enable false) = none ∧
    step off .operator true 2 (.enable true) = some (on, false) ∧
    step on .operator true 3 .revoke = some ({on with version := 4, epoch := 2}, false) := by decide

end Flint.ClientAdmin
