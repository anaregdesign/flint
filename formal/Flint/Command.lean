import Flint.Apply
import Flint.CommandAdmission

/-!
Flint #82. Project a single authenticated command and history onto committed
observations. Each successful CAS has one linearization point. Losing the
reply is distinct from losing durable state. Confirm is evidence of a
durable per-effect success, not merely the start of an external call.
-/
namespace Flint.Command

open CommandAdmission

structure Job where
  intent : Intent
  deadline : Nat
  required : List Nat
  deriving DecidableEq

inductive Phase | waiting | applied | completed | rejected deriving DecidableEq

structure State where
  phase : Phase := .waiting
  applications : Nat := 0
  done : List Nat := []
  deriving DecidableEq

inductive Event
  | execute (key : Intent) (now : Nat) (authorized : Bool)
  | confirm (key : Intent) (effect : Nat)
  | finish
  | lostReply
  | restart
  deriving DecidableEq

def step (j : Job) (s : State) : Event → State
  | .execute k now authorized =>
    if k ≠ j.intent ∨ s.phase ≠ .waiting then s
    else if authorized ∧ now < j.deadline ∧ j.required.Nodup then
      {s with phase := .applied, applications := s.applications + 1}
    else {s with phase := .rejected}
  | .confirm k id =>
    if k = j.intent ∧ s.phase = .applied ∧ id ∈ j.required ∧ id ∉ s.done then
      {s with done := id :: s.done}
    else s
  | .finish =>
    if s.phase = .applied ∧ j.required.all (s.done.contains ·) then
      {s with phase := .completed}
    else s
  | .lostReply | .restart => s

def invariant (j : Job) (s : State) : Prop :=
  (s.applications = if s.phase = .applied ∨ s.phase = .completed then 1 else 0) ∧
  (s.phase = .completed → ∀ id ∈ j.required, id ∈ s.done) ∧
  s.done.Nodup ∧ ∀ id ∈ s.done, id ∈ j.required

theorem apply_iff (j : Job) (s : State) (k : Intent) (now : Nat) (allowed : Bool) :
    (step j s (.execute k now allowed)).applications > s.applications ↔
      k = j.intent ∧ s.phase = .waiting ∧ allowed ∧ now < j.deadline ∧ j.required.Nodup := by
  simp only [step]
  grind

theorem preserve (j : Job) (s : State) (e : Event) (h : invariant j s) :
    invariant j (step j s e) := by
  obtain ⟨count, completion, unique, subset⟩ := h
  cases e with
  | execute k now auth =>
    simp only [step]
    split
    · exact ⟨count, completion, unique, subset⟩
    · rename_i first
      simp at first
      split <;> simp [invariant, count, first, unique] <;> exact subset
  | confirm k id =>
    simp only [step]
    split
    · rename_i facts
      simp [invariant, count, facts, unique]
      exact subset
    · exact ⟨count, completion, unique, subset⟩
  | finish =>
    simp only [step]
    split
    · rename_i ready
      simp [invariant, count, ready.1, unique]
      refine ⟨?_, subset⟩
      simpa using List.all_eq_true.mp ready.2
    · exact ⟨count, completion, unique, subset⟩
  | _ => exact ⟨count, completion, unique, subset⟩

def run (j : Job) (xs : List Event) : State := xs.foldl (step j) {}

theorem trace (j : Job) (xs : List Event) : invariant j (run j xs) := by
  unfold run
  suffices ∀ s, invariant j s → invariant j (xs.foldl (step j) s) from
    this {} (by simp [invariant])
  induction xs with
  | nil => exact fun _ h => h
  | cons e es ih => exact fun s h => ih _ (preserve j s e h)

theorem at_most_once (j : Job) (xs : List Event) : (run j xs).applications ≤ 1 := by
  rw [(trace j xs).1]
  split <;> decide

-- Only an authenticated confirmation can explain a completed effect.
theorem evidence (j : Job) (xs : List Event) (id : Nat)
    (done : id ∈ (run j xs).done) : Event.confirm j.intent id ∈ xs := by
  suffices ∀ s, id ∈ (xs.foldl (step j) s).done →
      id ∈ s.done ∨ Event.confirm j.intent id ∈ xs from by
    simpa using this {} done
  clear done
  induction xs with
  | nil => simp
  | cons e es ih =>
    intro s seen
    obtain existsNow | later := ih (step j s e) seen
    · cases e <;> simp only [step] at existsNow <;> grind
    · exact .inr (List.mem_cons_of_mem _ later)

theorem progress_persists (j : Job) (s : State) (xs : List Event) (id : Nat)
    (old : id ∈ s.done) : id ∈ (xs.foldl (step j) s).done := by
  induction xs generalizing s with
  | nil => exact old
  | cons e es ih =>
    apply ih
    cases e <;> simp only [step] <;> grind

-- The uncreated operation result is part of the SAME guarded batch as
-- the account mutation. It is retained across possible redrives.
open Flint.Apply in
theorem concurrent_first_write {before after : DB} {op : Key} {u v : Nat}
    {a b : Budget} {left right : List Op}
    (first : commit before u a left = some after)
    (claim : Op.mk op none .put ∈ left) (second : Op.mk op none .put ∈ right) :
    commit after v b right = none := by
  apply stale_rejects second
  have h := effect first claim
  simp at h
  simp [h]

inductive Reply | retry | more (position : Nat) | ack deriving DecidableEq

-- Authentication, current lease and binding checks precede this decision.
-- Every distinct successful unit adds one durable checkpoint unit.
def respond (s : State) (advertised : Nat) : Reply :=
  if advertised > s.done.length then .retry
  else if s.phase = .completed then .ack
  else if s.phase = .applied ∧ advertised < s.done.length ∧ s.done.length < 2^64 then
    .more s.done.length
  else .retry

theorem ack_iff (s : State) (p : Nat) :
    respond s p = .ack ↔ s.phase = .completed ∧ p ≤ s.done.length := by
  unfold respond
  grind

theorem ack_requires_success (j : Job) (xs : List Event) (n : Nat)
    (ack : respond (run j xs) n = .ack) :
    (run j xs).applications = 1 ∧ ∀ id ∈ j.required, Event.confirm j.intent id ∈ xs := by
  have fin := ((ack_iff _ _).mp ack).1
  exact ⟨by simp [(trace j xs).1, fin],
    fun id req => evidence j xs id ((trace j xs).2.1 fin id req)⟩

theorem continuation_iff (s : State) (n p : Nat) :
    respond s n = .more p ↔ s.phase = .applied ∧
      n < p ∧ p = s.done.length ∧ p < 2^64 := by
  unfold respond
  grind

-- After a lost Continue the same checkpoint can be reported. A broker
-- that already saw it cannot be asked to advance again without progress.
theorem repeat_checkpoint (j : Job) (s : State) (n p : Nat) (more : respond s n = .more p) :
    respond s p = .retry ∧ respond (step j s .restart) n = .more p := by
  obtain ⟨active, _, rfl, _⟩ := (continuation_iff _ _ _).mp more
  exact ⟨by simp [respond, active], more⟩

-- A durable confirmation for every required effect is sufficient for
-- a successful finish, even after a restart or when there are no targets.
theorem finish_iff (j : Job) (s : State) (n : Nat) (applied : s.phase = .applied) :
    respond (step j s .finish) n = .ack ↔
      (∀ id ∈ j.required, id ∈ s.done) ∧ n ≤ s.done.length := by
  rw [ack_iff]
  simp [step, applied, List.all_eq_true]
  split <;> simp_all <;> grind

theorem rollback_fence (s : State) (n : Nat) (lost : s.done.length < n) :
    respond s n = .retry := by simp [respond, lost]

-- Preserve the existing lexicographic ordering when attempts exceed 32.
def newer (c a d b : Nat) : Bool := decide (c < d ∨ c = d ∧ a < b)

theorem stale_cycle (c a d b : Nat) (old : d < c) : newer c a d b = false := by
  simp [newer]; omega

theorem rank_collision :
    0 * 32 + 33 = 1 * 32 + 1 ∧ newer 0 33 1 1 ∧ newer 1 1 0 33 = false := by decide

def validAttempt (maxContinuations budget attempt : Nat) : Bool :=
  decide (maxContinuations ≤ 65535 ∧ 1 ≤ budget ∧ budget ≤ 32 ∧
    0 < attempt ∧ attempt ≤ maxContinuations + budget)

theorem attempt_bound {limit budget a : Nat} (ok : validAttempt limit budget a) :
    0 < a ∧ a ≤ 65567 ∧ a < 2^32 := by
  simp [validAttempt] at ok
  omega

theorem extended_boundary :
    validAttempt 0 32 33 = false ∧ validAttempt 33 5 34 ∧
    validAttempt 65535 32 65567 ∧ validAttempt 65535 32 65568 = false := by decide

private def stop : Job := ⟨⟨1,2,3,4⟩,10,[5,6]⟩
private def accept := Event.execute stop.intent 9 true
private def sent := Event.confirm stop.intent

theorem resumption :
    let part := [accept, sent 5, .lostReply, .restart, accept, sent 5, .finish]
    let all := part ++ [sent 6, .finish, .lostReply, .restart, accept]
    respond (run stop part) 0 = .more 1 ∧
    respond (run stop part) 1 = .retry ∧
    respond (run stop all) 1 = .ack ∧ respond (run stop all) 3 = .retry ∧
    (run stop all).applications = 1 := by decide

theorem refusal :
    let bad := Event.execute stop.intent 10 true
    let other := {stop.intent with history := 2}
    (run stop [bad, .restart, accept]).phase = .rejected ∧
    (run stop [.execute stop.intent 9 false, accept]).applications = 0 ∧
    (run stop [.execute other 9 true]).phase = .waiting ∧
    (run {stop with required := [5,5]} [accept, sent 5, .finish]).phase = .rejected ∧
    respond (run stop [accept, sent 5, .confirm other 6, .finish]) 1 = .retry ∧
    respond (run {stop with required := []} [accept, .finish]) 0 = .ack := by decide

end Flint.Command
