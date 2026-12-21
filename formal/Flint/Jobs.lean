import Flint.Push

/-! D2. Fix an immutable (history, key, step, publication) and a valid Push.
Times below are integer milliseconds. Flashlight CAS serializes writes.
The adapter authenticates delivery, checks its binding and re-reads eligibility.
A receipt may be lost even though the state transition committed. -/
namespace Flint.Jobs

-- Order only, independent of retry policy. The adapter compares the pair
-- lexicographically so no machine multiplication or overflow is required.
def rank (cycle attempt : Nat) := cycle * 32 + attempt

theorem rank_order {cycle attempt next trial : Nat}
    (a : 0 < attempt ∧ attempt ≤ 32) (b : 0 < trial ∧ trial ≤ 32) :
    rank cycle attempt < rank next trial ↔ cycle < next ∨ cycle = next ∧ attempt < trial := by
  unfold rank
  omega

structure Claim where
  attempt : Nat
  stop : Nat
  deriving DecidableEq, Repr

structure Row where
  version : Nat
  lastAttempt : Nat
  claim : Option Claim
  closed : Bool
  deriving DecidableEq, Repr

def initial : Row := ⟨0, 0, none, false⟩

structure Request where
  version : Nat
  attempt : Nat
  now : Nat
  workEnd : Nat
  eligible : Bool

def busy (s : Row) (now : Nat) : Bool :=
  s.claim.any fun c => now < c.stop

def untilTime (deadline : Nat) (r : Request) :=
  min (r.now + 30000) (min deadline r.workEnd)

def claimable (deadline : Nat) (s : Row) (r : Request) : Bool :=
  !s.closed && r.eligible && !busy s r.now && decide
    (s.version = r.version ∧ s.lastAttempt < r.attempt ∧ r.now + 5000 ≤ untilTime deadline r)

def acquire (deadline : Nat) (s : Row) (r : Request) : Row :=
  if claimable deadline s r then
    ⟨s.version + 1, r.attempt, some ⟨r.attempt, untilTime deadline r⟩, false⟩
  else s

def owns (s : Row) (version attempt now : Nat) : Bool :=
  !s.closed && s.version == version &&
    s.claim.any fun c => c.attempt == attempt && now < c.stop

def send (s : Row) (version attempt now : Nat) (confirmed : Bool) : Bool :=
  confirmed && owns s version attempt now &&
    s.claim.any fun c => now + 5000 < c.stop

inductive Outcome | success | rejected | transient deriving DecidableEq

-- A temporary failure releases the claim. The immutable publication is
-- unchanged. A stale result can neither delete nor release another claim.
def finish (s : Row) (version attempt now : Nat) (out : Outcome) : Row :=
  if owns s version attempt now then
    ⟨s.version + 1, s.lastAttempt, none, out != .transient⟩
  else s

def response (s : Row) (version attempt now : Nat) (out : Outcome)
    (confirmed : Bool) : Push.Result :=
  if !confirmed || !owns s version attempt now then .unknown
  else match out with
    | .success => .completed
    | .rejected => .terminal true
    | .transient => .temporary

variable {d v a t : Nat} {s : Row} {r : Request}

theorem claim_guard (ok : claimable d s r) :
    s.closed = false ∧ r.eligible ∧ busy s r.now = false ∧ s.version = r.version ∧
    s.lastAttempt < r.attempt ∧ r.now + 5000 ≤ d ∧ r.now + 5000 ≤ r.workEnd := by
  simp [claimable, untilTime, Nat.le_min, and_assoc] at ok
  exact ok

theorem no_replay (ok : claimable d s r) (next : Request) (old : next.attempt ≤ r.attempt)
    (v a t : Nat) :
    let held := acquire d s r
    claimable d held next = false ∧
      claimable d (finish held v a t .transient) next = false := by
  simp only [acquire, ok, ↓reduceIte, finish]
  split <;> simp [claimable, Nat.not_lt.mpr old]

theorem send_margin (c : Claim) (held : s.claim = some c) (ok : send s v a t true) :
    t + 5000 < c.stop := by
  simp [send, held] at ok
  exact ok.2

theorem unknown_claim : send s v a t false = false := rfl

theorem lease_bound (ok : claimable d s r) :
    let next := acquire d s r
    next.claim = some ⟨r.attempt, untilTime d r⟩ ∧
    untilTime d r ≤ d ∧ untilTime d r ≤ r.workEnd ∧
    ∀ other : Request, other.now < untilTime d r → claimable d next other = false := by
  simp [acquire, busy, claimable] at * <;> grind [untilTime, busy]

theorem stale_completion (out : Outcome) (lost : owns s v a t = false) :
    finish s v a t out = s ∧ response s v a t out true = .unknown := by
  simp [finish, response, lost]

theorem expiry_replaces (ok : claimable d s r) (old : Claim)
    (held : s.claim = some old) (out : Outcome) (late : Nat) :
    old.stop ≤ r.now ∧
    finish (acquire d s r) s.version old.attempt late out = acquire d s r := by
  have idle := (claim_guard ok).2.2.1
  simp [busy, held] at idle
  simp [idle, acquire, ok, finish, owns]

theorem retry_bound (held : owns s v a t) :
    finish s v a t .transient = ⟨s.version + 1, s.lastAttempt, none, false⟩ ∧
    response s v a t .transient true = .temporary := by
  simp [finish, response, held]

theorem ack_iff (out : Outcome) (confirmed : Bool) :
    Push.durable (response s v a t out confirmed) ↔
      confirmed ∧ owns s v a t ∧ out ≠ .transient := by
  cases out <;> cases confirmed <;> cases h : owns s v a t <;> simp [response, h, Push.durable]

theorem expired_never_sends (c : Claim) (held : s.claim = some c) (late : c.stop ≤ t) :
    send s v a t true = false := by
  simp [send, owns, held, Nat.not_lt.mpr late]

inductive Action
  | push (r : Request)
  | complete (version attempt now : Nat) (out : Outcome)
  | retire

def step (d : Nat) (s : Row) : Action → Row
  | .push req => acquire d s req
  | .complete version attempt now out => finish s version attempt now out
  | .retire => if s.closed then s else ⟨s.version+1, s.lastAttempt, none, true⟩

def safe (d : Nat) (s : Row) : Prop :=
  (s.closed = true → s.claim = none) ∧ ∀ c, s.claim = some c → c.stop ≤ d

theorem trace_safe (events : List Action) (valid : safe d s) :
    let last := events.foldl (step d) s
    safe d last ∧ s.version ≤ last.version ∧ s.lastAttempt ≤ last.lastAttempt ∧
    (s.closed = true → last = s) := by
  induction events generalizing s with
  | nil => simp [valid]
  | cons e rest ih =>
    have one : safe d (step d s e) ∧ s.version ≤ (step d s e).version ∧
        s.lastAttempt ≤ (step d s e).lastAttempt ∧
        (s.closed = true → step d s e = s) := by
      cases e with
      | push req =>
        by_cases ok : claimable d s req = true
        · have live := (claim_guard ok).1
          have limit := (lease_bound ok).2.1
          have fresh := Nat.le_of_lt (claim_guard ok).2.2.2.2.1
          simp [step, acquire, ok, safe, live, limit, fresh]
        · simp [step, acquire, ok, valid]
      | complete version attempt now out =>
        by_cases ok : owns s version attempt now = true
        · have live : s.closed = false := by simp [owns] at ok; exact ok.1.1
          simp [step, finish, ok, safe, live]
        · simp [step, finish, ok, valid]
      | retire =>
        cases h : s.closed
        · simp [step, h, safe]
        · simp [step, h, valid]
    obtain ⟨inv, mono, ordered, stays⟩ := ih one.1
    simp only [List.foldl_cons]
    refine ⟨inv, Nat.le_trans one.2.1 mono, Nat.le_trans one.2.2.1 ordered, ?_⟩
    intro closed
    rw [stays (by rw [one.2.2.2 closed, closed]), one.2.2.2 closed]

theorem initial_safe (d : Nat) : safe d initial := by simp [safe, initial]

theorem recovery_examples :
    let first := acquire 60000 initial ⟨0,1,0,10000,true⟩
    let next := acquire 60000 first ⟨1,2,10000,30000,true⟩
    let released := finish next 2 2 12000 .transient
    let final := acquire 60000 released ⟨3,3,14000,34000,true⟩
    send first 1 1 0 true ∧ ¬send first 1 1 0 false ∧
    acquire 60000 first ⟨1,2,9999,30000,true⟩ = first ∧
    finish next 1 1 10000 .success = next ∧ send next 2 2 10000 true ∧
    ¬Push.durable (response next 2 2 12000 .transient true) ∧
    (finish final 4 3 15000 .success).closed ∧
    ¬Push.durable (response final 4 3 15000 .success false) := by decide

end Flint.Jobs
