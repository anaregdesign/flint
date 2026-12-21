import Flint.Connection

/-!
Model the edition visible under the guarded issuer snapshot. A version includes
the issuer and Namespace history. The translation is checked against that edition
before recording a decision. The deletion case stores only the services under
review. A successful new exchange always adds or reopens its service.
-/
namespace Flint.Center

structure Terms where
  account : Nat
  edition : Nat
  custom : Bool
  accepted : Option Nat
  deriving DecidableEq

def needs (s : Terms) := s.custom && s.accepted != some s.edition

def accept (s : Terms) (account version : Nat) (translated : Bool) : Option Terms :=
  if needs s ∧ s.account = account ∧ s.edition = version ∧ translated then
    some { s with accepted := some version }
  else none

variable {s t : Terms} {account version : Nat} {translated : Bool}

theorem acceptance_binding (ok : accept s account version translated = some t) :
    s.account = account ∧ s.edition = version ∧ translated ∧
    t.accepted = some version ∧ needs t = false := by
  unfold accept at ok
  split at ok
  · rename_i checks
    cases ok
    simp [checks.2.1, checks.2.2.1, checks.2.2.2, needs]
  · contradiction

theorem reaccept (ok : accept s account version translated = some t)
    (next : Nat) (fresh : next ≠ version) :
    let published := { t with edition := next, custom := true }
    needs published = true ∧ accept published account version translated = none := by
  have stored := (acceptance_binding ok).2.2.2.1
  simp [accept, needs, stored, fresh, Ne.symm fresh]

inductive Progress where
  | pending | followUp | confirmed
  deriving DecidableEq

structure Case where
  deleted : Bool
  version : Nat
  services : Nat → Option Progress

def exchanged (c : Case) (app : Nat) : Case :=
  { c with services := fun i => if i = app then some .pending else c.services i }

def canClose (c : Case) (seen : Nat) : Prop :=
  c.deleted ∧ c.version = seen ∧ ∀ i status, c.services i = some status → status = .confirmed

theorem completion (c : Case) (seen : Nat) (ok : canClose c seen)
    (app : Nat) (listed : c.services app ≠ none) :
    c.deleted ∧ c.version = seen ∧ c.services app = some .confirmed := by
  obtain ⟨d, v, checked⟩ := ok
  refine ⟨d, v, ?_⟩
  cases h : c.services app with
  | none => contradiction
  | some item => rw [checked app item h]

theorem reopened (c : Case) (app seen : Nat) :
    ¬canClose (exchanged c app) seen := by
  intro ok
  have impossible := ok.2.2 app .pending (by simp [exchanged])
  contradiction

theorem review_isolation (c : Case) {app other : Nat} (distinct : other ≠ app) :
    (exchanged c app).services other = c.services other := by simp [exchanged, distinct]

open Connection

def reduce (c : State) (remove : List String) : State :=
  { withdraw c with claims := c.claims.filter (fun x => !remove.contains x) }

theorem exact_withdrawal (c : State) (remove : List String) (claim : String) :
    claim ∈ (reduce c remove).claims ↔ claim ∈ c.claims ∧ claim ∉ remove := by
  simp [reduce]

theorem stale_permissions (c : State) (remove : List String) :
    active (reduce c remove) c.generation = active c c.generation ∧
    granted (reduce c remove) c.generation = [] := by
  refine ⟨rfl, ?_⟩
  have stale : c.generation ≠ (reduce c remove).generation := by
    intro eq
    have impossible := congrArg Generation.consent eq
    simp [reduce, withdraw] at impossible
  simp [granted, current, stale]

end Flint.Center
