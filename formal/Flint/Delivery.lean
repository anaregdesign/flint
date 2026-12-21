import Flint.Jobs
import Flint.Outbox

/-! D1 to D2. One eligible SMTP or RP job after its first submission.
The Worker authenticates the immutable reference and supplies the ordered
attempt from Whistle. Only a new Push can request another claim. -/
namespace Flint.Delivery

structure State where
  intent : Outbox.Intent
  job : Jobs.Row
  deriving DecidableEq

structure Push where
  id : Outbox.Identity
  publication : Nat
  request : Jobs.Request

def bound (j : Outbox.Intent) (p : Push) : Bool :=
  decide (j.id = p.id) && match j.state with
    | .pending | .lookupOnly => true
    | .accepted pid => decide (p.publication = pid)
    | .quarantined => false

-- Publish can still be awaiting its response. Bind the ID and acquire
-- the lease in the same guarded decision, or leave both projections unchanged.
def claim (d : Nat) (s : State) (p : Push) : State :=
  if bound s.intent p && Jobs.claimable d s.job p.request then
    ⟨{s.intent with state := .accepted p.publication}, Jobs.acquire d s.job p.request⟩
  else s

theorem changed_iff (d : Nat) (s : State) (p : Push) :
    claim d s p ≠ s ↔ bound s.intent p ∧ Jobs.claimable d s.job p.request := by
  by_cases ok : bound s.intent p = true ∧ Jobs.claimable d s.job p.request = true
  · simp only [claim, ok.1, ok.2, Jobs.acquire, Bool.and_self, ↓reduceIte]
    simp
    intro eq
    have := congrArg (fun st : State => st.job.version) eq
    simp at this
  · simp [claim, ok]

theorem quarantine_blocks (d : Nat) (s : State) (p : Push)
    (h : s.intent.state = .quarantined) : claim d s p = s := by
  simp [claim, bound, h]

theorem replacement_guard {d pid : Nat} {s : State} {p : Push}
    (accepted : s.intent.state = .accepted pid) (changed : claim d s p ≠ s) :
    p.id = s.intent.id ∧ p.publication = pid ∧ s.job.version = p.request.version ∧
    Jobs.busy s.job p.request.now = false ∧ s.job.lastAttempt < p.request.attempt ∧
    (claim d s p).intent = s.intent ∧ (claim d s p).job.lastAttempt = p.request.attempt := by
  obtain ⟨binding, ok⟩ := (changed_iff d s p).mp changed
  obtain ⟨_, _, free, ver, newer, _⟩ := Jobs.claim_guard ok
  have ids := binding
  simp [bound, accepted] at ids
  refine ⟨ids.1.symm, ids.2, ver, free, newer, ?_, ?_⟩
  · simp [claim, binding, ok, ids.2, ← accepted]
  · simp [claim, binding, ok, Jobs.acquire]

inductive Action
  | push (p : Push)
  | reply (read : Outbox.Intent) (o : Outbox.Observation)
  | complete (version attempt now : Nat) (out : Jobs.Outcome)

def step (d : Nat) (s : State) : Action → State
  | .push p => claim d s p
  | .reply read o =>
      {s with intent := (Outbox.remember (some s.intent) read o).getD s.intent}
  | .complete v a t out => {s with job := Jobs.finish s.job v a t out}

-- Across delayed replies, competing Pushes and completions the binding
-- is stable. The same or an older attempt cannot take a second claim.
theorem accepted_trace {pid : Nat} (d : Nat) (s : State) (events : List Action)
    (accepted : s.intent.state = .accepted pid) :
    let next := events.foldl (step d) s
    next.intent = s.intent ∧ s.job.lastAttempt ≤ next.job.lastAttempt ∧
    ∀ p, p.request.attempt ≤ s.job.lastAttempt → claim d next p = next := by
  induction events generalizing s with
  | nil =>
    refine ⟨rfl, Nat.le_refl _, ?_⟩
    intro p old
    apply Decidable.byContradiction
    intro changed
    exact Nat.not_lt.mpr old (replacement_guard accepted changed).2.2.2.2.1
  | cons e rest ih =>
    have one : (step d s e).intent = s.intent ∧
        s.job.lastAttempt ≤ (step d s e).job.lastAttempt := by
      cases e with
      | reply read o => simp [step, Outbox.receipt_stable _ _ _ _ accepted]
      | complete v a t out => simp [step, Jobs.finish]; split <;> simp
      | push p =>
        by_cases h : claim d s p = s
        · simp [step, h]
        · obtain ⟨_, _, _, _, newer, same, last⟩ := replacement_guard accepted h
          exact ⟨same, by simp only [step, last]; exact Nat.le_of_lt newer⟩
    obtain ⟨same, mono, fenced⟩ := ih (step d s e) (by rw [one.1, accepted])
    exact ⟨same.trans one.1, Nat.le_trans one.2 mono,
      fun p old => fenced p (Nat.le_trans old one.2)⟩

theorem competing_recovery {d : Nat} {s : State} {p q : Push}
    (changed : claim d s p ≠ s) (sameVersion : q.request.version = p.request.version) :
    claim d (claim d s p) q = claim d s p := by
  obtain ⟨binding, ok⟩ := (changed_iff d s p).mp changed
  have ver := (Jobs.claim_guard ok).2.2.2.1
  have stale : (claim d s p).job.version ≠ q.request.version := by
    simp [claim, binding, ok, Jobs.acquire, sameVersion, ver]
  exact Decidable.byContradiction fun h =>
    stale (Jobs.claim_guard ((changed_iff _ _ _).mp h).2).2.2.2.1

theorem early_push_example :
    let id : Outbox.Identity := ⟨1, 2, 0, 3⟩
    let s : State := ⟨⟨id, 100, .pending⟩, Jobs.initial⟩
    let first := claim 60000 s ⟨id, 7, ⟨0, 1, 0, 30000, true⟩⟩
    let late := step 60000 first (.reply s.intent .conflict)
    let newer : Push := ⟨id, 7, ⟨1, 2, 30000, 60000, true⟩⟩
    first.intent.state = .accepted 7 ∧ first.job.lastAttempt = 1 ∧ late = first ∧
    claim 60000 late {newer with publication := 8} = late ∧
    (claim 60000 late newer).job.lastAttempt = 2 := by decide

end Flint.Delivery
