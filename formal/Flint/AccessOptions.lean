import Flint.SelfService

/-!
An external identity is an exact pair of provider issuer and subject labels.
A verified callback includes nonce, transaction, browser and provider checks.
Code labels stand for per-account keyed digests, under a guarded account read.
A successful redemption issues only the existing short-lived replacement grant.
-/
namespace Flint.AccessOptions

open Administration

abbrev Principal := Nat × Nat
abbrev Owners := Principal → Option Nat

structure Options where
  staff : Bool
  linked : Option Principal
  codes : List Nat

def eligible (u : Account.State) (o : Options) : Bool :=
  decide (u.status = .active ∧ u.admin = false ∧ o.staff = false ∧ u.recoveryLocked = false)

def redeem (u : Account.State) (o : Options) (email code : Nat) : Option Options :=
  if eligible u o ∧ u.email = email ∧ code ∈ o.codes then
    some { o with codes := o.codes.filter (· != code) }
  else none

variable {u : Account.State} {o next : Options} {email code : Nat}

theorem redemption_policy (ok : redeem u o email code = some next) :
    u.status = .active ∧ u.admin = false ∧ o.staff = false ∧
    u.recoveryLocked = false ∧ u.email = email ∧ code ∈ o.codes := by
  unfold redeem at ok
  split at ok
  · rename_i checks
    simpa [eligible, and_assoc] using checks
  · contradiction

theorem single_use (ok : redeem u o email code = some next) :
    code ∉ next.codes ∧ ∀ addr, redeem u next addr code = none := by
  unfold redeem at ok
  split at ok
  · cases ok
    simp [redeem]
  · contradiction

def external (u : Account.State) (o : Options) (owners : Owners)
    (principal : Principal) (verified : Bool) : Bool :=
  verified && eligible u o &&
    decide (o.linked = some principal ∧ owners principal = some u.id)

def link (r : Request) (p : Option Proof) (o : Options) (owners : Owners)
    (principal : Principal) (verified : Bool) : Option (Options × Owners) :=
  if SelfService.verify r p ∧ eligible r.user o ∧ verified ∧
      o.linked = none ∧ owners principal = none then
    some ({ o with linked := some principal },
      fun k => if k = principal then some r.user.id else owners k)
  else none

variable {r : Request} {p : Option Proof} {owners after : Owners}
    {principal : Principal} {verified : Bool}

theorem explicit_link (ok : link r p o owners principal verified = some (next, after)) :
    SelfService.verify r p ∧ verified ∧ o.linked = none ∧ owners principal = none ∧
    external r.user next after principal verified ∧
    ∀ k, k ≠ principal → after k = owners k := by
  unfold link at ok
  split at ok
  · rename_i checks
    obtain ⟨proof, policy, assertion, free, unused⟩ := checks
    cases ok
    simp [external, eligible] at policy ⊢
    simp [proof, assertion, free, unused, policy]
    exact fun _ _ ne eq => False.elim (ne eq)
  · contradiction

theorem exact_login (ok : external u o owners principal verified) :
    verified ∧ eligible u o ∧ o.linked = some principal ∧ owners principal = some u.id := by
  simpa [external, and_assoc] using ok

theorem unique_owner {other : Account.State} {options : Options}
    (first : external u o owners principal verified)
    (second : external other options owners principal verified) :
    u.id = other.id := by
  exact Option.some.inj ((exact_login first).2.2.2.symm.trans (exact_login second).2.2.2)

def retire (o : Options) : Options := { o with linked := none, codes := [] }

theorem retired_denied (account : Account.State) (options : Options)
    (ledger : Owners) (pair : Principal) (address secret : Nat) :
    external account (retire options) ledger pair true = false ∧
    redeem account (retire options) address secret = none := by
  simp [external, redeem, retire]

def ordinarySignup (invitationOnly invited : Bool) (id address : Nat) : Option Account.State :=
  if invitationOnly && !invited then none else some (Account.signup id address)

theorem invitation_gate {invited : Bool} {id address : Nat}
    (ok : ordinarySignup true invited id address = some u) :
    invited ∧ u.admin = false ∧ u.status = .pending ∧ u.email = address := by
  cases invited <;> simp [ordinarySignup] at ok
  cases ok
  simp [Account.signup]

end Flint.AccessOptions
