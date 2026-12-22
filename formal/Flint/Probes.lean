namespace Flint.Probes

-- OPS-01. A failed readiness check affects traffic, never liveness.
inductive Probe where
  | live | ready
  deriving DecidableEq

def status (probe : Probe) (draining healthy : Bool) : Nat :=
  match probe with
  | .live => 204
  | .ready => if draining || !healthy then 503 else 204

theorem live (d h : Bool) : status .live d h = 204 := rfl

theorem ready (d h : Bool) :
    status .ready d h = (if d = false ∧ h = true then 204 else 503) := by
  cases d <;> cases h <;> decide


-- HP-01..03. Only a serving process can emit a response.
inductive Route where | liveness | readiness | unknown
inductive Verb where | get | head | other

def reply (r : Route) (v : Verb) (drained passed : Bool) : Nat :=
  match r, v with
  | .unknown, _ => 404
  | _, .other => 405
  | .liveness, _ => status .live drained passed
  | .readiness, _ => status .ready drained passed

theorem same_head (r : Route) (d p : Bool) : reply r .head d p = reply r .get d p := by
  cases r <;> rfl

theorem drain_overrides (p : Bool) :
    reply .readiness .get true p = 503 ∧ reply .liveness .get true p = 204 := by
  cases p <;> decide

inductive Event where | beginCheck | complete | drain
structure State where
  draining : Bool := false
  running : Bool := false

def mayStart (s : State) (ageMs : Nat) (cached : Bool) : Bool :=
  !s.draining && !s.running && !(cached && ageMs < 1000)

def step (s : State) (e : Event) : State :=
  match e with
  | .beginCheck => {s with running := s.running || mayStart s 0 false}
  | .complete => {s with running := false}
  | .drain => {s with draining := true}

theorem no_overlap (s : State) (t : Nat) (c : Bool) (h : s.running = true) :
    mayStart s t c = false := by simp [mayStart, h]

theorem expiry (t : Nat) : mayStart {} t true = true ↔ 1000 ≤ t := by simp [mayStart]

theorem drain_sticky (s : State) (events : List Event) (h : s.draining = true) :
    (events.foldl step s).draining = true := by
  induction events generalizing s with
  | nil => exact h
  | cons e es ih =>
    apply ih
    cases e <;> simp [step, h]

example : (step {} .beginCheck).running = true := by decide
example : reply .readiness .head false true = 204 := by decide

end Flint.Probes
