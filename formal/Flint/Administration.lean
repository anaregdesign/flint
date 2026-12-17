import Flint.Account
import Flint.Apply

/- The roster is the issuer-wide count of active administrators. The caller
   classifies a guarded target transition as join or leave exactly once.
   Account.run describes ordinary steps between administrative role changes. -/
namespace Flint.Administration

structure Roster where
  closed : Bool
  active : Nat
  version : Nat
  deriving DecidableEq

inductive Change where
  | setup | join | leave
  deriving DecidableEq

def transition (s : Roster) (seen : Nat) (change : Change) : Option Roster :=
  if s.version ≠ seen then none
  else match change with
    | .setup => if !s.closed && s.active == 0 then some ⟨true, 1, seen + 1⟩ else none
    | .join => if s.closed then some ⟨true, s.active + 1, seen + 1⟩ else none
    | .leave => if s.closed && decide (1 < s.active) then some ⟨true, s.active - 1, seen + 1⟩ else none

variable {s t : Roster} {v : Nat} {c : Change}

theorem transition_safe (h : transition s v c = some t) :
    t.closed = true ∧ t.active > 0 ∧ s.version = v ∧ t.version = v + 1 := by
  cases c <;> simp [transition] at h <;> obtain ⟨eq, _, rfl⟩ := h <;> simp_all <;> omega

theorem setup_unique (h : transition s v .setup = some t) :
    s.closed = false ∧ s.active = 0 ∧ t.active = 1 ∧ ∀ w, transition t w .setup = none := by
  simp [transition] at h
  obtain ⟨_, ⟨a, b⟩, rfl⟩ := h
  simp [a, b, transition]

theorem competing_change (h : transition s v c = some t) (other : Change) :
    transition t v other = none := by
  have inc := (transition_safe h).2.2.2
  simp [transition, inc]

theorem last_admin (h : s.active ≤ 1) : transition s v .leave = none := by
  simp [transition, Nat.not_lt.mpr h]

def run (current : Roster) : List (Nat × Change) → Option Roster
  | [] => some current
  | (seen, action) :: rest =>
    (transition current seen action).bind fun next => run next rest

theorem closed_forever (xs : List (Nat × Change)) (h : run s xs = some t)
    (start : s.closed = true ∧ s.active > 0) :
    t.closed = true ∧ t.active > 0 := by
  induction xs generalizing s with
  | nil => simp [run] at h; subst t; exact start
  | cons pair rest ih =>
    rcases pair with ⟨seen, action⟩
    obtain ⟨next, ok, tail⟩ := Option.bind_eq_some_iff.mp h
    exact ih tail ⟨(transition_safe ok).1, (transition_safe ok).2.1⟩

/-- A proof is retrieved by a secret digest. Existence and the check against
    the current session, history and account are in the same transaction. -/
structure Proof where
  actor : Nat
  session : Nat
  revision : Nat
  history : Nat
  expiry : Nat
  reauth : Bool
  deriving DecidableEq

structure Request where
  user : Account.State
  sessionOwner : Nat
  sessionEpoch : Nat
  session : Nat
  revision : Nat
  history : Nat
  now : Nat
  sessionLive : Bool
  originOK : Bool

def permits (r : Request) : Bool :=
  r.originOK && r.sessionLive && r.user.admin &&
    Account.accepts r.user r.sessionOwner r.sessionEpoch

def consume (r : Request) (p : Option Proof) : Option (Option Proof) :=
  p.bind fun e =>
    if permits r ∧ e.reauth ∧ e.actor = r.user.id ∧ e.session = r.session ∧
        e.revision = r.revision ∧ e.history = r.history ∧ r.now < e.expiry
    then some none else none

variable {r : Request} {p : Option Proof} {next : Option Proof}

theorem current_administrator (h : permits r = true) :
    r.originOK ∧ r.sessionLive ∧ r.user.admin ∧ r.user.status = .active ∧
    r.user.id = r.sessionOwner ∧ r.user.epoch = r.sessionEpoch := by
  simpa [permits, Account.accepts, and_assoc] using h

theorem fresh_proof (h : consume r p = some next) :
    permits r ∧ ∃ e, p = some e ∧ e.reauth ∧ e.actor = r.user.id ∧
      e.session = r.session ∧ e.revision = r.revision ∧ e.history = r.history ∧ r.now < e.expiry := by
  obtain ⟨e, hp, guard⟩ := Option.bind_eq_some_iff.mp h
  split at guard
  · rename_i ok
    exact ⟨ok.1, e, hp, ok.2⟩
  · contradiction

theorem no_reuse (h : consume r p = some next) (another : Request) :
    consume another next = none := by
  obtain ⟨_, _, guard⟩ := Option.bind_eq_some_iff.mp h
  split at guard
  · cases guard; rfl
  · contradiction

def setRole (r : Request) (p : Option Proof) (target : Account.State) (admin : Bool) :
    Option Account.State := do
  let _ ← consume r p
  if target.id ≠ r.user.id ∧ target.status = .active ∧ target.admin ≠ admin then
    some {target with admin, epoch := target.epoch + 1, recoveryLocked := true}
  else none

theorem role_boundary {a b : Account.State} {role : Bool} (h : setRole r p a role = some b) :
    permits r ∧ a.id ≠ r.user.id ∧ b.id = a.id ∧ b.admin = role ∧
    b.keys = a.keys ∧ Account.accepts b a.id a.epoch = false := by
  obtain ⟨_, valid, guard⟩ := Option.bind_eq_some_iff.mp h
  split at guard
  · rename_i ok
    cases guard
    simp [Account.accepts, ok.1, (fresh_proof valid).1]
  · contradiction

def changeMembership (s : Roster) (seen : Nat) (before after : Bool) : Option Roster :=
  if before == after then some s
  else transition s seen (if after then .join else .leave)

def counted (a : Account.State) : Bool := a.admin && decide (a.status = .active)

def manage (s : Roster) (seen : Nat) (r : Request) (p : Option Proof)
    (a : Account.State) (role : Bool) : Option (Account.State × Roster) := do
  let b ← setRole r p a role
  let roster ← changeMembership s seen (counted a) (counted b)
  pure (b, roster)

theorem role_and_roster {a b : Account.State} {role : Bool}
    (h : manage s v r p a role = some (b,t)) :
    permits r ∧ s.version = v ∧ t.active > 0 ∧ t.closed = true ∧
    t.version = v + 1 ∧ Account.accepts b a.id a.epoch = false := by
  obtain ⟨b', ok, rest⟩ := Option.bind_eq_some_iff.mp h
  obtain ⟨t', roster, finish⟩ := Option.bind_eq_some_iff.mp rest
  change some (b', t') = some (b,t) at finish
  cases finish
  have boundary := role_boundary ok
  obtain ⟨_, _, change⟩ := Option.bind_eq_some_iff.mp ok
  split at change
  · rename_i valid
    cases change
    have changed : counted a ≠ counted { a with admin := role, epoch := a.epoch + 1, recoveryLocked := true } := by
      simp [counted, valid.2.1, valid.2.2]
    simp only [changeMembership, beq_iff_eq, ite_eq_right changed] at roster
    obtain ⟨closed, pos, seen, inc⟩ := transition_safe roster
    exact ⟨boundary.1, seen, pos, closed, inc, boundary.2.2.2.2.2⟩
  · contradiction

theorem suspended_removal {a : Account.State} (h : a.status = .suspended) :
    changeMembership s v (counted a) false = some s := by
  simp [changeMembership, counted, h]

theorem examples :
    run ⟨false, 0, 0⟩ [(0, .setup), (1, .join), (2, .leave)] = some ⟨true, 1, 3⟩ ∧
    run ⟨false, 0, 0⟩ [(0, .setup), (1, .setup)] = none ∧
    run ⟨true, 2, 7⟩ [(7, .leave), (7, .leave)] = none := by decide

end Flint.Administration
