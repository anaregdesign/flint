import Flint.Identity
import Flint.Apply

/-!
Refinement for one issuer's two permanent reservation indexes. The ledger
carries the decoded values. The database projection tracks occupancy and
versions. Key encoding and decoding are obligations of the Go adapter.
-/
namespace Flint.Allocation
open Apply

def consistent (i : String) (db : DB) (t : Identity.Ledger) : Prop :=
  (∀ a s, (db (.subject a s)).isSome = (t.byKey i a s).isSome) ∧
  (∀ v, (db (.owner v)).isSome = (t.reserved i v).isSome)

/-- Observations of an active account and an approved, enabled registration
with a resolved sector. Each observation carries its own update time. -/
structure Request where
  account : Nat
  accountTime : Nat
  client : Nat
  clientTime : Nat
  sector : String
  candidate : String
  operation : Nat

def batch (r : Request) : List Op :=
  [⟨.account r.account, some r.accountTime, .check⟩,
   ⟨.client r.client, some r.clientTime, .check⟩,
   ⟨.subject r.account r.sector, none, .put⟩,
   ⟨.owner r.candidate, none, .put⟩,
   ⟨.receipt r.operation, none, .put⟩]

def reserve (i : String) (db : DB) (t : Identity.Ledger) (r : Request)
    (stamp : Nat) (budget : Budget) : Option (DB × Identity.Ledger) := do
  let u ← Identity.allocate t i r.account r.sector r.candidate
  let next ← commit db stamp budget (batch r)
  return (next, u)

variable {i : String} {db next : DB} {t u : Identity.Ledger} {r : Request}
    {stamp : Nat} {budget : Budget}

theorem reserved (ok : reserve i db t r stamp budget = some (next, u)) :
    Identity.allocate t i r.account r.sector r.candidate = some u ∧
    commit db stamp budget (batch r) = some next := by
  simp [reserve, bind, Option.bind_eq_some_iff, pure] at ok
  obtain ⟨_, h, _, h', rfl, rfl⟩ := ok
  exact ⟨h, h'⟩

theorem preserves_ledger (inv : Identity.Invariant t) (sync : consistent i db t)
    (ok : reserve i db t r stamp budget = some (next, u)) :
    consistent i next u ∧ Identity.Invariant u ∧
    u.byKey i r.account r.sector = some r.candidate := by
  obtain ⟨added, written⟩ := reserved ok
  refine ⟨?_, Identity.allocate_invariant inv added, Identity.allocate_writes added⟩
  rw [(committed written).2.2.2.2.2]
  unfold Identity.allocate at added
  split at added
  · cases added
    constructor
    · intro a s
      simp [batch, changes, eq_comm (a := r.account), eq_comm (a := r.sector)]
      split <;> simp [sync.1]
    · intro v
      simp [batch, changes, eq_comm (a := r.candidate)]
      split <;> simp [sync.2]
  · contradiction

theorem competing_write_rejected (ok : reserve i db t r stamp budget = some (next, u))
    (other : Request) (s : Nat) (cost : Budget)
    (collision : (other.account = r.account ∧ other.sector = r.sector) ∨
      other.candidate = r.candidate) :
    commit next s cost (batch other) = none := by
  have first := (reserved ok).2
  rcases collision with ⟨a, d⟩ | v
  · exact single_reservation (k := .subject r.account r.sector) first
      (by simp [batch]) (by simp [batch, a, d])
  · exact single_reservation (k := .owner r.candidate) first
      (by simp [batch]) (by simp [batch, v])

end Flint.Allocation
