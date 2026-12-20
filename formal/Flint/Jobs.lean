/-!
One external notification and its fixed issuer, history and deadline.
Times are nonnegative seconds. Versions stand for fresh Flashlight stamps.
Every successful step is a serialized, guarded change of the same job.
The actor, eligibility checks, input binding and receipt are verified outside
this model. A lost claim reply can leave a durable lease. Permission to
start external I/O requires independent confirmation and a fresh time check.
A terminal row models absence under a non-reused key.
-/
namespace Flint.Jobs

inductive Role where
  | server | executor | reconciler | admin
  deriving DecidableEq

structure Policy where
  history : Nat
  deadline : Nat
  retry : Nat

structure Lease where
  id : Nat
  start : Nat
  stop : Nat
  deriving DecidableEq

structure Row where
  generation : Nat
  version : Nat
  due : Nat
  lease : Option Lease
  failed : Bool
  closed : Bool

structure Request where
  role : Role
  history : Nat
  generation : Nat
  version : Nat
  now : Nat
  eligible : Bool

def current (p : Policy) (s : Row) (r : Request) : Bool :=
  decide (r.history = p.history ∧ r.generation = s.generation ∧
    r.version = s.version ∧ s.closed = false)

def claimable (p : Policy) (s : Row) (r : Request) : Bool :=
  current p s r && r.eligible && decide (r.role = .executor ∧ s.lease = none ∧
    s.due ≤ r.now ∧ r.now < p.deadline)

def claimed (p : Policy) (s : Row) (r : Request) (token : Nat) : Row :=
  { s with
    version := s.version + 1, failed := false,
    lease := some ⟨token, r.now, min (r.now + 30) p.deadline⟩ }

def owns (p : Policy) (s : Row) (r : Request) (l : Lease) : Bool :=
  current p s r && decide (r.role = .executor ∧ s.lease = some l ∧
    l.start ≤ r.now ∧ r.now < l.stop ∧ r.now < p.deadline)

def send (p : Policy) (s : Row) (r : Request) (l : Lease) (confirmed : Bool) : Bool :=
  confirmed && owns p s r l

def close (s : Row) : Row :=
  { s with version := s.version + 1, closed := true, lease := none }

def reschedule (s : Row) (due : Nat) (failed : Bool) : Row :=
  { s with
    generation := s.generation + 1, version := s.version + 1,
    due, failed, lease := none }

inductive Action where
  | claim (token : Nat)
  | finish (lease : Lease) (success : Bool)
  | recover (lease : Lease)
  | manual
  | retire
  | cancelWake

-- Delivery cancellation is advisory. Only a guarded row transition can
-- invalidate a generation. An unsendable retry can remain until cleanup.
def step (p : Policy) (s : Row) (event : Request × Action) : Row :=
  let (r, a) := event
  if current p s r then
    match a with
    | .claim id => if claimable p s r then claimed p s r id else s
    | .finish l ok =>
      if owns p s r l then
        if ok then close s else reschedule s (l.start + p.retry) true
      else s
    | .recover l =>
      if r.role = .reconciler ∧ s.lease = some l ∧ l.stop ≤ r.now ∧
          r.now < p.deadline ∧ r.eligible then
        reschedule s (max r.now (l.start + p.retry)) false
      else s
    | .manual =>
      if r.role = .admin ∧ r.eligible ∧ s.failed ∧ s.lease = none ∧ r.now < p.deadline then
        reschedule s r.now false
      else s
    | .retire =>
      if (r.role = .executor ∨ r.role = .reconciler) ∧
          (p.deadline ≤ r.now ∨ r.eligible = false) then close s else s
    | .cancelWake => s
  else s

variable {p : Policy} {s : Row} {r : Request} {l : Lease}

theorem claim_guard (ok : claimable p s r = true) :
    r.history = p.history ∧ r.generation = s.generation ∧ r.version = s.version ∧
    s.closed = false ∧ r.eligible = true ∧ r.role = .executor ∧ s.lease = none ∧
    s.due ≤ r.now ∧ r.now < p.deadline := by
  simpa [claimable, current, and_assoc] using ok

theorem unknown_claim (p : Policy) (s : Row) (r : Request) (l : Lease) :
    send p s r l false = false := rfl

theorem lease_bound (ok : claimable p s r = true) (token : Nat) :
    let t := step p s (r, .claim token)
    t.lease = some ⟨token, r.now, min (r.now + 30) p.deadline⟩ ∧
    r.now < min (r.now + 30) p.deadline ∧
    ∀ other, claimable p t other = false := by
  have guard : current p s r = true := by
    simp only [claimable, Bool.and_eq_true] at ok
    exact ok.1.1
  have live := (claim_guard ok).2.2.2.2.2.2.2.2
  simp only [step, guard, ok, ↓reduceIte]
  refine ⟨rfl, by omega, ?_⟩
  intro other
  simp [claimable, claimed]

-- The incoming Whistle message, including its original due time, is
-- unchanged by a claim. The retry schedule derives from the lease start.
theorem leased_generation_immutable (p : Policy) (s : Row) (r : Request) (token : Nat) :
    let t := step p s (r, .claim token)
    t.generation = s.generation ∧ t.due = s.due := by
  simp only [step]
  repeat' first | split | simp [claimed]

theorem stale_completion (ok : Bool)
    (stale : r.history ≠ p.history ∨ r.generation ≠ s.generation ∨ r.version ≠ s.version ∨
      s.lease ≠ some l ∨ l.stop ≤ r.now ∨ p.deadline ≤ r.now) :
    step p s (r, .finish l ok) = s := by
  have lost : owns p s r l ≠ true := by
    intro heldLease
    simp only [owns, current, Bool.and_eq_true, decide_eq_true_eq] at heldLease
    obtain ⟨⟨h, g, v, _⟩, _, held, _, live, usable⟩ := heldLease
    simp [h, g, v, held, Nat.not_le.mpr live, Nat.not_le.mpr usable] at stale
  simp [step, lost]

theorem recovery (guard : current p s r = true) (role : r.role = .reconciler)
    (held : s.lease = some l) (eligible : r.eligible = true) (live : r.now < p.deadline) :
    step p s (r, .recover l) =
      if l.stop ≤ r.now then reschedule s (max r.now (l.start + p.retry)) false else s := by
  simp [step, guard, role, held, eligible, live]

theorem retry_bound (held : owns p s r l = true) :
    let t := step p s (r, .finish l false)
    t.generation = s.generation + 1 ∧ t.lease = none ∧ t.due = l.start + p.retry ∧
    ∀ next, claimable p t next = true → l.start + p.retry ≤ next.now ∧ next.now < p.deadline := by
  have guard : current p s r = true := by
    simp only [owns, Bool.and_eq_true] at held
    exact held.1
  simp only [step, guard, held, ↓reduceIte]
  refine ⟨rfl, rfl, rfl, ?_⟩
  intro next ok
  exact (claim_guard ok).2.2.2.2.2.2.2

theorem cancel_fences (guard : current p s r = true) (role : r.role = .admin)
    (failed : s.failed = true) (free : s.lease = none) (eligible : r.eligible = true)
    (live : r.now < p.deadline) (late : Request) :
    let t := step p s (r, .manual)
    t.generation = s.generation + 1 ∧ t.failed = false ∧ t.due = r.now ∧
    step p t (late, .cancelWake) = t := by
  simp [step, guard, role, failed, free, eligible, live, reschedule]

-- Even after repeated unknown results, delayed requests and competing
-- attempts, versions and generations cannot decrease or reopen a closed row.
theorem trace_safe (p : Policy) (s : Row) (events : List (Request × Action)) :
    let t := events.foldl (step p) s
    s.generation ≤ t.generation ∧ s.version ≤ t.version ∧ (s.closed = true → t = s) := by
  induction events generalizing s with
  | nil => simp
  | cons event rest ih =>
    have mono : s.generation ≤ (step p s event).generation ∧ s.version ≤ (step p s event).version := by
      rcases event with ⟨r, a⟩
      cases a <;> simp only [step] <;> repeat' first | split | simp [claimed, close, reschedule]
    obtain ⟨g, v, _⟩ := ih (step p s event)
    simp only [List.foldl_cons]
    refine ⟨Nat.le_trans mono.1 g, Nat.le_trans mono.2 v, ?_⟩
    intro closed
    have same : step p s event = s := by simp [step, current, closed]
    rw [same]
    exact (ih s).2.2 closed

theorem old_generation (events : List (Request × Action)) (a : Action)
    (old : r.generation < s.generation) :
    let t := events.foldl (step p) s
    step p t (r, a) = t ∧ claimable p t r = false := by
  have stale := Nat.ne_of_lt (Nat.lt_of_lt_of_le old (trace_safe p s events).1)
  simp [step, claimable, current, stale]

theorem expired_never_sends (events : List (Request × Action)) (l : Lease) (confirmed : Bool)
    (ended : p.deadline ≤ r.now) :
    let t := events.foldl (step p) s
    claimable p t r = false ∧ send p t r l confirmed = false := by
  simp [claimable, send, owns, Nat.not_lt.mpr ended]

end Flint.Jobs
