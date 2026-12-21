namespace Flint.Outbox

/- The same immutable wire reference is used for every attempt at admitting
one step. The durable first-send timestamp is part of the write guard, not
the wire payload. Times here are Unix nanoseconds, before wire conversion. -/
structure Identity where
  history : Nat
  key : Nat
  step : Nat
  wire : Nat
  deriving DecidableEq

inductive State | pending | lookupOnly | accepted (pid : Nat) | quarantined
  deriving DecidableEq

structure Intent where
  id : Identity
  first : Nat
  state : State
  deriving DecidableEq

/- Only the transaction that first persisted the timestamp has fresh
evidence. Every other attempt starts with unknown, then obtains either a
receipt, a conflict, an error, or an explicit miss from LookupPublish. -/
inductive Evidence | fresh | unknown | missing deriving DecidableEq
inductive Decision | publish (id : Identity) | lookup | latch | stop deriving DecidableEq

def window : Nat := 604800000000000
def budget : Nat := 4000000000

def plan (j : Intent) (now : Nat) (e : Evidence) : Decision :=
  match j.state with
  | .pending =>
    if j.first ≤ now ∧ now + budget < j.first + window then
      if e = .unknown then .lookup else .publish j.id
    else .latch
  | .lookupOnly => .lookup
  | .accepted _ | .quarantined => .stop

theorem publish_fence (j : Intent) (now : Nat) (e : Evidence) (i : Identity) :
    plan j now e = .publish i ↔
      j.state = .pending ∧ j.first ≤ now ∧ now + budget < j.first + window ∧
      (e = .fresh ∨ e = .missing) ∧ j.id = i := by
  cases hs : j.state <;> cases e <;> simp [plan, hs] <;> split <;> simp_all <;> grind

theorem exact_boundary (j : Intent) (now : Nat) (e : Evidence) (h : j.state = .pending)
    (late : j.first + window ≤ now + budget) :
    plan j now e = .latch := by
  simp [plan, h, Nat.not_lt.mpr late]

inductive Observation | latch | conflict | receipt (pid : Nat) deriving DecidableEq

def observe : Observation → State
  | .latch => .lookupOnly
  | .conflict => .quarantined
  | .receipt pid => .accepted pid

-- The write is conditional on the same step and first-send timestamp. A
-- matching receipt may resolve a lookup-only row, even after the window.
def remember (s : Option Intent) (read : Intent) (o : Observation) : Option Intent :=
  match s with
  | none => none
  | some j => if j.id = read.id ∧ j.first = read.first ∧
      (j.state = .pending ∨ j.state = .lookupOnly)
    then some {j with state := observe o} else some j

theorem no_resurrection (read : Intent) (o : Observation) : remember none read o = none := rfl

theorem stale_reply (j read : Intent) (o : Observation)
    (h : j.id ≠ read.id ∨ j.first ≠ read.first) :
    remember (some j) read o = some j := by
  simp only [remember]
  split <;> simp_all

theorem receipt_stable (j read : Intent) (pid : Nat) (o : Observation)
    (h : j.state = .accepted pid) :
    remember (some j) read o = some j := by simp [remember, h]

theorem conflict_quarantine (j read : Intent) (o : Observation) (now : Nat) (e : Evidence)
    (h : j.state = .pending ∨ j.state = .lookupOnly) :
    let q := {j with state := State.quarantined}
    remember (some j) j .conflict = some q ∧ remember (some q) read o = some q ∧
      plan q now e = .stop := by
  simp [remember, h, observe, plan]

-- Push may bind the publication before a response is observed. No late
-- receipt, conflict or clock observation may then overwrite the claim.
theorem claim_wins (j read : Intent) (pid : Nat) (o : Observation)
    (h : j.state = .pending ∨ j.state = .lookupOnly) :
    remember (remember (some j) j (.receipt pid)) read o =
      some {j with state := .accepted pid} := by
  simp [remember, h, observe]

theorem rollback_latch (j : Intent) (now : Nat) (e : Evidence) (h : j.state = .pending)
    (unsafeClock : now < j.first ∨ j.first + window ≤ now + budget) :
    plan j now e = .latch ∧
      remember (some j) j .latch = some {j with state := .lookupOnly} := by
  have outside : ¬ (j.first ≤ now ∧ now + budget < j.first + window) := by omega
  simp [plan, h, outside, remember, observe]

-- Once latched, any sequence of replies for that intent leaves it
-- lookup-only, accepted or quarantined, even when the clock is restored.
theorem lookup_only_stable (j : Intent) (now : Nat) (e : Evidence)
    (changes : List (Intent × Observation)) (h : j.state = .lookupOnly) :
    plan j now e = .lookup ∧ ∃ next,
      changes.foldl (fun cur op => remember cur op.1 op.2) (some j) = some next ∧
      next.state ≠ .pending ∧ ∀ i, plan next now e ≠ .publish i := by
  refine ⟨by simp [plan, h], ?_⟩
  have closed : j.state ≠ .pending := by simp [h]
  clear h
  induction changes generalizing j with
  | nil =>
    refine ⟨j, rfl, closed, ?_⟩
    intro i p
    exact closed ((publish_fence _ _ _ _).mp p).1
  | cons op rest ih =>
    simp only [List.foldl_cons, remember]
    split
    · apply ih
      cases op.2 <;> simp [observe]
    · exact ih _ closed

theorem accepted_stable (j : Intent) (now pid : Nat) (e : Evidence)
    (h : j.state = .accepted pid) : plan j now e = .stop := by simp [plan, h]

-- The last nanosecond with a full call budget still fits. Equality does not.
example : plan ⟨⟨1,2,0,3⟩, 100, .pending⟩ 604796000000099 .missing =
    .publish ⟨1,2,0,3⟩ := by decide
example : plan ⟨⟨1,2,0,3⟩, 100, .pending⟩ 604796000000100 .missing = .latch := by decide

-- D3. One transaction emits a bounded prefix (purged items or new event
-- children) and replaces the parent with the remaining work. The caller
-- verifies the route, tombstone and cursor. Empty suffixes retire the row.
def maxStep : Nat := 2^64 - 1

def advance (old : Identity) (wire : Nat) (items : List Nat) (count : Nat) :
    Option (Identity × List Nat × List Nat) :=
  if old.step < maxStep ∧ 0 < count ∧ count ≤ 20 ∧ count < items.length then
    some ({old with step := old.step + 1, wire}, items.take count, items.drop count)
  else none

theorem bounded_progress {old next : Identity} {w n : Nat} {items done rest : List Nat}
    (ok : advance old w items n = some (next, done, rest)) :
    next.history = old.history ∧ next.key = old.key ∧ next.step = old.step + 1 ∧
    next.step ≤ maxStep ∧ 0 < done.length ∧ done.length ≤ 20 ∧
    done ++ rest = items ∧ 0 < rest.length ∧ rest.length < items.length := by
  simp [advance] at ok
  obtain ⟨⟨step, pos, cap, more⟩, rfl, rfl, rfl⟩ := ok
  simp [Nat.min_eq_left (Nat.le_of_lt more)]
  omega

theorem overflow_fenced (old : Identity) (last : old.step = maxStep)
    (wire n : Nat) (items : List Nat) : advance old wire items n = none := by
  simp [advance, last]

theorem old_step_fenced {old next : Identity} {w n : Nat} {items done rest : List Nat}
    (ok : advance old w items n = some (next, done, rest)) (first other : Nat)
    (state : State) (o : Observation) :
    let current : Intent := ⟨next, first, .pending⟩
    remember (some current) ⟨old, other, state⟩ o = some current := by
  have newer := (bounded_progress ok).2.2.1
  apply stale_reply
  left
  intro eq
  have same : next.step = old.step := congrArg Identity.step eq
  omega

/- Cursor writes compare the observed version. Rows not attempted before the
request ends are carried forward. A failed row remains in the source index.
A token can exist even when the returned page is empty. -/
structure Scan where
  revision : Nat
  cutoff : Nat
  pending : List Nat
  token : Option Nat
  deriving DecidableEq

def save (cur read : Scan) (count : Nat) : Option Scan :=
  if cur.revision ≠ read.revision then some cur
  else if count < read.pending.length ∨ read.token.isSome then
    some {read with revision := read.revision+1, pending := read.pending.drop count}
  else none

theorem competing_progress (cur read : Scan) (n : Nat) (lost : cur.revision ≠ read.revision) :
    save cur read n = some cur := by simp [save, lost]

theorem no_skipped_suffix (s : Scan) (n : Nat) (unvisited : n < s.pending.length) :
    ∃ after, save s s n = some after ∧ after.cutoff = s.cutoff ∧
      s.pending.take n ++ after.pending = s.pending ∧ after.token = s.token := by
  simp [save, unvisited]

theorem empty_page (s : Scan) (t : Nat) (tok : s.token = some t) (empty : s.pending = []) :
    save s s 0 = some {s with revision := s.revision+1} := by
  simp [save, tok, empty]

theorem finish_walk (s : Scan) (last : s.token = none) :
    save s s s.pending.length = none := by simp [save, last]

end Flint.Outbox
