import Flint.Jobs

namespace Flint.Outbox

/- Each planned publication has one immutable identity. All times use Unix
milliseconds. The first send is fenced by a write before the network call.
A scan only discovers candidates. Every action revalidates the row. -/
structure Identity where
  history : Nat
  key : Nat
  generation : Nat
  deriving DecidableEq

structure Intent where
  id : Identity
  first : Nat
  publication : Option Nat
  leased : Bool
  deriving DecidableEq

def remember (s : Option Intent) (observed : Identity) (pid : Nat) : Option Intent :=
  match s with
  | none => none
  | some j => if j.id = observed ∧ j.publication = none ∧ j.leased = false
    then some {j with publication := some pid} else some j

theorem no_resurrection (i : Identity) (id : Nat) : remember none i id = none := rfl

theorem stale_reply (j : Intent) (i : Identity) (id : Nat)
    (h : j.id ≠ i ∨ j.leased = true ∨ j.publication ≠ none) :
    remember (some j) i id = some j := by
  simp only [remember]
  split <;> simp_all

theorem receipt_stable (s : Option Intent) (i : Identity) (id other : Nat) :
    remember (remember s i id) i other = remember s i id := by
  cases s with
  | none => rfl
  | some j =>
    by_cases h : j.id = i ∧ j.publication = none ∧ j.leased = false
    · obtain ⟨h₁,h₂,h₃⟩ := h
      simp [remember,h₁,h₂,h₃]
    · simp [remember,h]

inductive Decision | publish | lookupOnly | poll | recover | wait
  deriving DecidableEq

def window : Nat := 604800000

def plan (j : Intent) (now leaseEnd : Nat) : Decision :=
  if j.leased then if now < leaseEnd then .wait else .recover
  else if j.publication.isSome then .poll
  else if j.first ≤ now ∧ now < j.first + window then .publish else .lookupOnly

theorem publish_fence (j : Intent) (now leaseEnd : Nat)
    (p : plan j now leaseEnd = .publish) :
    j.leased = false ∧ j.publication = none ∧ j.first ≤ now ∧ now < j.first + window := by
  cases j with
  | mk i f pub l => cases l <;> cases pub <;> simp_all [plan] <;> split at p <;> simp_all

theorem exact_boundary (j : Intent) (endAt : Nat) :
    plan j (j.first + window) endAt ≠ .publish := by
  intro h
  have h' := (publish_fence _ _ _ h).2.2.2
  omega

theorem no_early_recovery (j : Intent) (now leaseEnd : Nat)
    (live : j.leased = true) (early : now < leaseEnd) :
    plan j now leaseEnd = .wait := by simp [plan, live, early]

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

-- A Push can race the saving of the broker's publication ID. A winning
-- claim must retain its exact version until settlement.
def project (p : Jobs.Policy) (key first : Nat) (s : Jobs.Row) : Intent :=
  ⟨⟨p.history, key, s.generation⟩, first, none, s.lease.isSome⟩

theorem claim_wins (p : Jobs.Policy) (key first token pid : Nat)
    (s : Jobs.Row) (r : Jobs.Request) :
    let prior := project p key first s
    let next := project p key first (Jobs.claimed p s r token)
    next.id = prior.id ∧ remember (some next) prior.id pid = some next := by
  simp [project, Jobs.claimed, remember]

-- An expired lease makes the job a recovery candidate. A released
-- transport needs positive acknowledgement before a new generation.
inductive Transport | pending | dead | gone | acknowledged
  deriving DecidableEq

def canRecover (j : Intent) (now untilTime : Nat) (status : Transport) : Bool :=
  j.leased && decide (untilTime ≤ now ∧ status = .acknowledged)

theorem recovery_fence (j : Intent) (now untilTime : Nat) (status : Transport) :
    canRecover j now untilTime status = true ↔
      j.leased = true ∧ untilTime ≤ now ∧ status = .acknowledged := by
  simp [canRecover]

end Flint.Outbox
