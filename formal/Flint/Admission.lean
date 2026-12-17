namespace Flint.Admission

structure Bucket where
  count : Nat
  untilTime : Nat
  deriving DecidableEq

structure Lane where
  total : Bucket
  recipient : Bucket
  nextAttempt : Nat
  deriving DecidableEq

structure Policy where
  window : Nat
  cooldown : Nat
  total : Nat
  reserve : Nat
  perAddress : Nat
  paused : Bool

inductive Purpose where
  | signup | recovery | email
  deriving DecidableEq

def valid (p : Policy) : Prop :=
  0 < p.reserve ∧ p.reserve < p.total ∧ p.total ≤ 1000000 ∧
    0 < p.perAddress ∧ 0 < p.window ∧ 0 < p.cooldown

def budget (p : Policy) (kind : Purpose) : Nat :=
  if kind = .recovery then p.reserve else p.total - p.reserve

def increment (b : Bucket) (now window : Nat) : Bucket :=
  if now < b.untilTime then {b with count := b.count + 1} else ⟨1, now + window⟩

/-- The caller selects the recovery pool or the shared signup and email
change pool. The lane carries the matching address counters. Eligibility
of the account is deliberately absent from the decision. -/
def admit (p : Policy) (kind : Purpose) (s : Lane) (now : Nat) : Option Lane :=
  let a := increment s.recipient now p.window
  let t := increment s.total now p.window
  if (kind ≠ .signup ∨ p.paused = false) ∧ s.nextAttempt ≤ now ∧
      a.count ≤ p.perAddress ∧ t.count ≤ budget p kind then
    some ⟨t, a, now + p.cooldown⟩
  else none

variable {p : Policy} {s next : Lane} {k : Purpose} {now : Nat}

theorem quotas (ok : admit p k s now = some next) :
    s.nextAttempt ≤ now ∧ next.nextAttempt = now + p.cooldown ∧
    next.recipient.count ≤ p.perAddress ∧ next.total.count ≤ budget p k := by
  simp only [admit] at ok
  split at ok <;> grind

theorem pause (closed : p.paused = true) :
    admit p .signup s now = none ∧
    admit p .recovery s now = admit {p with paused := false} .recovery s now := by
  simp [admit, closed, budget]

theorem reserved (well : valid p) :
    0 < budget p .recovery ∧ 0 < budget p .signup ∧
    budget p .email = budget p .signup ∧ budget p .signup + budget p .recovery = p.total := by
  simp [budget, valid] at *
  omega

theorem no_early_retry {later : Nat} (ok : admit p k s now = some next)
    (early : later < now + p.cooldown) : admit p k next later = none := by
  have blocked : ¬ next.nextAttempt ≤ later := by rw [(quotas ok).2.1]; omega
  simp [admit, blocked]

theorem boundaries :
    let policy : Policy := ⟨60, 10, 5, 2, 2, false⟩
    let lane : Lane := ⟨⟨3, 60⟩, ⟨1, 65⟩, 61⟩
    (admit policy .signup lane 60).isNone ∧
    admit policy .signup lane 61 = some ⟨⟨1, 121⟩, ⟨2, 65⟩, 71⟩ ∧
    (admit policy .email {lane with nextAttempt := 0} 59).isNone ∧
    (admit {policy with paused := true} .recovery lane 65).isSome := by decide

inductive Access where
  | collect | operate
  deriving DecidableEq

def permitted (operator metrics presented : String) (purpose : Access) : Bool :=
  !presented.isEmpty && operator != metrics &&
    presented == (if purpose = .collect then metrics else operator)

theorem separation (a b : String) :
    permitted a b b .operate = false ∧ permitted a b a .collect = false := by
  simp [permitted]
  grind

end Flint.Admission
