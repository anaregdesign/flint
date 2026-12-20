/-!
A delegated role is a single grant on an active, protected account.
The full administrator can operate all views. Proof consumption and
the mutation both take place in the enclosing guarded transaction.
-/
namespace Flint.Platform

inductive View where
  | support | audit | clients | administration
  deriving DecidableEq

structure Actor where
  active : Bool
  full : Bool
  locked : Bool
  role : Option View
  epoch : Nat

def permits (a : Actor) (v : View) (epoch : Nat) (write fresh : Bool) : Prop :=
  a.active ∧ a.epoch = epoch ∧ (write → fresh) ∧
  (a.full ∨ (a.locked ∧ a.role = some v ∧ v ≠ .administration ∧ (write → v = .clients)))

variable {a : Actor} {v : View} {epoch : Nat} {write fresh : Bool}

theorem delegated_scope (ok : permits a v epoch write fresh) (staff : a.full = false) :
    a.locked ∧ a.role = some v ∧ v ≠ .administration ∧ (write → v = .clients) := by
  exact ok.2.2.2.resolve_left (by simp [staff])

theorem delegated_write (ok : permits a v epoch true fresh) (staff : a.full = false) :
    v = .clients ∧ fresh := by
  exact ⟨(delegated_scope ok staff).2.2.2 rfl, ok.2.2.1 rfl⟩

def assign (a : Actor) (role : Option View) :=
  { a with role, locked := true, epoch := a.epoch + 1 }

theorem retired (role : Option View) :
    ¬ permits (assign a role) v a.epoch write fresh := by
  intro ok
  have h := ok.2.1
  simp [assign] at h

structure Notice where
  history : Nat
  client : Nat
  subject : Nat
  destination : Nat
  deadline : Nat
  id : Nat

structure Route where
  client : Nat
  enabled : Bool
  destination : Nat

def prepare (n : Notice) (r : Route) (history now : Nat) : Option (Nat × Nat × Nat) :=
  if n.history = history ∧ now < n.deadline ∧ r.enabled ∧
      n.client = r.client ∧ n.destination = r.destination then
    some (r.client, n.subject, n.id)
  else none

theorem bound_delivery {n : Notice} {r : Route} {history now : Nat} {payload : Nat × Nat × Nat}
    (ok : prepare n r history now = some payload) :
    n.history = history ∧ now < n.deadline ∧ r.enabled ∧ n.client = r.client ∧
    n.destination = r.destination ∧ payload = (n.client, n.subject, n.id) := by
  unfold prepare at ok
  split at ok
  · rename_i h
    rcases h with ⟨a, b, c, d, e⟩
    cases ok
    exact ⟨a, b, c, d, e, by rw [d]⟩
  · contradiction

def restore (expected : Option Nat) (actual : Nat) (previous : Bool) : Bool :=
  match expected with
  | none => true
  | some digest => previous && digest == actual

theorem checked_restore {expected actual : Nat} {previous : Bool}
    (ok : restore (some expected) actual previous) : previous ∧ expected = actual := by
  simpa [restore] using ok

end Flint.Platform
