/-!
The offline initializer runs with traffic stopped. Each step represents a
confirmed, guarded Flashlight decision in one Namespace. The version abstracts
a fresh deployment update time. A restore also requires external fencing,
reconciliation and a match for any supplied checkpoint. Copies of a Namespace
and unconfirmed decisions are outside this projection.

The roster and job validation flags represent successful completion, including
all pages. A policy identity covers the issuer, approved clients, signing
material and lifetime checks. Live registry edits require their own exact
transaction guards. The index probes are read-only.
-/
namespace Flint.Replicas

inductive Role where
  | server | worker
  deriving DecidableEq

structure Target where
  issuer : Nat
  history : Nat
  policy : Nat
  deriving DecidableEq

inductive Phase where
  | incompatible | initializing | ready
  deriving DecidableEq

structure State where
  issuer : Option Nat
  history : Nat
  used : List Nat
  version : Nat
  phase : Phase
  roster : Bool
  policy : Option Nat
  checked : Bool
  writes : Nat
  deriving DecidableEq

-- Reject another schema even for an explicit restore.
def canBegin (s : State) (t : Target) (previous : Option Nat) (verified : Bool) : Bool :=
  if s.phase = .incompatible then false else
  match s.issuer, previous with
  | none, none => decide (t.history ∉ s.used)
  | some i, none => decide (i = t.issuer ∧ s.history = t.history ∧ s.history ∈ s.used)
  | some i, some old => decide (verified ∧ i = t.issuer ∧ s.history = old ∧
      old ∈ s.used ∧ t.history ∉ s.used)
  | none, some _ => false

def beginInit (s : State) (t : Target) (previous : Option Nat) (verified : Bool) : State :=
  if canBegin s t previous verified then
    { s with
      issuer := some t.issuer
      history := t.history
      used := s.used.insert t.history
      version := s.version + 1
      phase := .initializing
      checked := false }
  else s

inductive Task where
  | census | reconcile (policy : Nat) | checkJobs | finish (t : Target)

def complete (s : State) (t : Target) : Bool :=
  decide (s.issuer = some t.issuer ∧ s.history = t.history ∧
    t.history ∈ s.used ∧ s.roster ∧ s.policy = some t.policy ∧ s.checked)

def runTask (s : State) (observed : Nat) (task : Task) : State :=
  if s.phase = .initializing ∧ s.version = observed then
    match task with
    | .census => { s with roster := true }
    | .reconcile p => { s with policy := some p }
    | .checkJobs => { s with checked := true }
    | .finish t =>
      if complete s t then { s with version := s.version + 1, phase := .ready } else s
  else s

def openReplica (s : State) (_role : Role) (t : Target) (indexes : Bool) : Option Nat :=
  if indexes ∧ s.phase = .ready ∧ complete s t then some s.version else none

-- Request and delivery mutations check the original deployment version in
-- the same atomic change as their own effects.
def commit (s : State) (observed : Nat) : State :=
  if s.phase = .ready ∧ observed = s.version then { s with writes := s.writes + 1 }
  else s

inductive Action where
  | start (role : Role) (t : Target) (indexes : Bool)
  | beginInit (t : Target) (previous : Option Nat) (verified : Bool)
  | runTask (version : Nat) (task : Task)
  | write (version : Nat)

def step (s : State) : Action → State
  | .start _ _ _ => s
  | .beginInit t old ok => beginInit s t old ok
  | .runTask v task => runTask s v task
  | .write v => commit s v

variable {s : State} {t : Target} {v old : Nat} {verified indexes : Bool}

theorem startup_iff (role : Role) :
    openReplica s role t indexes = some v ↔
      indexes ∧ s.phase = .ready ∧ s.issuer = some t.issuer ∧
      s.history = t.history ∧ t.history ∈ s.used ∧ s.roster ∧
      s.policy = some t.policy ∧ s.checked ∧ v = s.version := by
  simp [openReplica, complete, and_assoc] <;> grind

theorem startup_read_only (roles : List Role) :
    roles.foldl (fun db role => step db (.start role t indexes)) s = s := by
  induction roles with
  | nil => rfl
  | cons _ _ ih => exact ih

theorem restore_requires_evidence (ok : canBegin s t (some old) verified) :
    verified ∧ s.issuer = some t.issuer ∧ old = s.history ∧ old ∈ s.used ∧
      t.history ∉ s.used ∧ t.history ≠ old := by
  cases h : s.issuer <;> simp [canBegin, h] at ok <;> grind

theorem incompatible_closed (bad : s.phase = .incompatible) (previous : Option Nat)
    (role : Role) : beginInit s t previous verified = s ∧
      openReplica s role t indexes = none := by
  simp [beginInit, canBegin, openReplica, bad]

theorem interrupted_init (ok : canBegin s t (some old) verified)
    (role : Role) (target : Target) :
    openReplica (beginInit s t (some old) verified) role target indexes = none := by
  simp [openReplica, beginInit, ok]

theorem finish_requires_all (pending : s.phase = .initializing)
    (done : (runTask s v (.finish t)).phase = .ready) :
    v = s.version ∧ complete s t := by
  simp [runTask, pending] at done
  split at done <;> grind

theorem initializer_fenced (task : Task) (stale : v ≠ s.version) :
    runTask s v task = s := by
  simp [runTask, Ne.symm stale]

theorem initialized_replicas (previous : Option Nat) (ok : canBegin s t previous verified)
    (role : Role) :
    let db := beginInit s t previous verified
    let steps := [Task.census, .reconcile t.policy, .checkJobs, .finish t]
    let final := steps.foldl (fun current task => runTask current db.version task) db
    openReplica final role t true = some (s.version + 2) := by
  simp [openReplica, beginInit, ok, runTask, complete]

private theorem monotone (db : State) (a : Action) :
    db.version ≤ (step db a).version ∧ ∀ h ∈ db.used, h ∈ (step db a).used := by
  cases a with
  | start => simp [step]
  | write =>
    simp only [step, commit]
    split <;> simp
  | beginInit =>
    simp only [step, beginInit]
    split <;> simp <;> grind
  | runTask _ task =>
    cases task <;> simp only [step, runTask] <;> split <;> try split
    all_goals simp

theorem trace_preserves_fences (actions : List Action) :
    s.version ≤ (actions.foldl step s).version ∧
    ∀ h ∈ s.used, h ∈ (actions.foldl step s).used := by
  induction actions generalizing s with
  | nil => exact ⟨Nat.le_refl _, fun _ h => h⟩
  | cons a tail ih =>
    obtain ⟨advance, keep⟩ := monotone s a
    obtain ⟨later, retained⟩ := ih (s := step s a)
    exact ⟨Nat.le_trans advance later, fun h mem => retained h (keep h mem)⟩

theorem stale_writer_trace (previous : Option Nat) (ok : canBegin s t previous verified)
    (actions : List Action) :
    let final := actions.foldl step (beginInit s t previous verified)
    commit final s.version = final := by
  have bound := (trace_preserves_fences (s := beginInit s t previous verified) actions).1
  have first : (beginInit s t previous verified).version = s.version + 1 := by
    simp [beginInit, ok]
  have stale : s.version ≠ (actions.foldl step (beginInit s t previous verified)).version := by
    omega
  simp only [commit, stale, and_false, ↓reduceIte]

end Flint.Replicas
