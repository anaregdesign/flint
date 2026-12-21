namespace Flint.Wake

/- Model one local consumer and one pending slot. Each step is an atomic
   offer, take or finish. The gate between Push and local pages,
   durable state, HTTP authentication, clocks, scheduling and eventual
   delivery belong to other proofs or runtime tests. -/
structure State where
  busy : Bool := false
  pending : Bool := false
  deriving DecidableEq, Repr

def offer (s : State) : State := { s with pending := true }

def commit (s : State) (confirmed outbox : Bool) : State :=
  if confirmed && outbox then offer s else s

def take (s : State) : State :=
  if !s.busy && s.pending then ⟨true, false⟩ else s

def finish (s : State) : State := { s with busy := false }

theorem commit_exact (s : State) (confirmed outbox : Bool) :
    (commit s confirmed outbox).pending = (s.pending || (confirmed && outbox)) ∧
    (commit s confirmed outbox).busy = s.busy := by
  cases s with
  | mk b p => cases p <;> cases confirmed <;> cases outbox <;> decide +revert

def offers (s : State) (xs : List (Bool × Bool)) : State :=
  xs.foldl (fun prior c => commit prior c.1 c.2) s

-- Arbitrary concurrent offers, linearized between two consumer takes.
theorem offers_exact (s : State) (xs : List (Bool × Bool)) :
    (offers s xs).pending = (s.pending || xs.any (fun c => c.1 && c.2)) ∧
    (offers s xs).busy = s.busy := by
  induction xs generalizing s with
  | nil => simp [offers]
  | cons x xs ih =>
    change (offers (commit s x.1 x.2) xs).pending = _ ∧
           (offers (commit s x.1 x.2) xs).busy = _
    rw [(ih _).1, (ih _).2, (commit_exact s x.1 x.2).1, (commit_exact s x.1 x.2).2]
    simp [Bool.or_assoc]

theorem unresolved (s : State) (outbox : Bool) : commit s false outbox = s := by
  rfl

theorem coalesce (s : State) : offer (offer s) = offer s := by rfl

theorem single_consumer (s : State) (h : s.busy = true) : take s = s := by
  simp [take, h]

theorem wake_during_scan (s : State) :
    take (finish (offer s)) = ⟨true, false⟩ := by rfl

-- A lost post-commit wake is recovered when an independent startup,
-- assignment or fallback signal arrives and the idle consumer runs.
theorem recovery_example :
    take (offer (commit {} false true)) = ⟨true, false⟩ ∧
    take (commit {} true true) = ⟨true, false⟩ ∧
    take (commit {} true false) = {} := by decide

end Flint.Wake
