import Std

/-!
One issuer, account and client. The adapter checks the account, exact client,
session and pending flow, then supplies the two counters read under the same
version guard. Positive naturals model counters that cannot wrap. Only a
successful code exchange commits a connection or expands its permissions.
-/
namespace Flint.Connection

structure Generation where
  grant : Nat
  consent : Nat
  deriving DecidableEq

structure State where
  generation : Generation
  connected : Bool
  claims : List String
  deriving DecidableEq

def initial : State := ⟨⟨1, 1⟩, false, []⟩

def needsConfirmation (s : State) : Bool := !s.connected

/-- Paused consent and code exchange check both counters. Both must be positive. -/
def current (s : State) (g : Generation) : Bool :=
  decide (0 < g.grant ∧ 0 < g.consent ∧ g = s.generation)

def allowed (s : State) (g : Generation) (claims : List String) (confirmed : Bool) : Bool :=
  current s g && (confirmed || (!needsConfirmation s && claims.all s.claims.contains))

def connect (s : State) (claims : List String) : State :=
  {s with connected := true, claims := (s.claims ++ claims).eraseDups}

def withdraw (s : State) : State :=
  {s with claims := [], generation := {s.generation with consent := s.generation.consent + 1}}

def disconnect (s : State) : State :=
  ⟨⟨s.generation.grant + 1, s.generation.consent + 1⟩, false, []⟩

def active (s : State) (g : Generation) : Bool :=
  s.connected && decide (0 < g.grant ∧ 0 < g.consent ∧ g.grant = s.generation.grant)

def granted (s : State) (g : Generation) : List String :=
  if active s g && current s g then s.claims else []

/-- Each extension is a committed update of this connection. The exchange
constructor covers only exchanges authorized against the preceding state. -/
inductive History (start : State) : State → Prop where
  | same : History start start
  | exchange {s g claims approved} :
    History start s → allowed s g claims approved → History start (connect s claims)
  | withdrawal {s} : History start s → History start (withdraw s)
  | disconnection {s} : History start s → History start (disconnect s)

variable {s later : State} {g : Generation} {cs : List String} {approved : Bool}

theorem approval_required (ok : allowed s g cs approved) :
    current s g ∧ (needsConfirmation s ∨ (∃ c ∈ cs, c ∉ s.claims) → approved) := by
  simp [allowed] at ok
  grind

theorem monotone_history (h : History s later) :
    s.generation.grant ≤ later.generation.grant ∧
    s.generation.consent ≤ later.generation.consent := by
  induction h <;> simp [connect, withdraw, disconnect] <;> omega

theorem withdrawal_final (h : History (withdraw s) later)
    (prior : g.consent ≤ s.generation.consent) :
    active (withdraw s) g = active s g ∧
    current later g = false ∧
    allowed later g cs approved = false ∧
    granted later g = [] := by
  have lt := (monotone_history h).2
  have stale : g ≠ later.generation := by
    simp [withdraw] at lt
    intro eq
    rw [eq] at prior
    omega
  refine ⟨rfl, ?_⟩
  simp [current, allowed, granted, stale]

theorem disconnect_final (h : History (disconnect s) later)
    (prior : g.grant ≤ s.generation.grant) :
    current later g = false ∧
    allowed later g cs approved = false ∧
    active later g = false ∧ granted later g = [] := by
  have lt := (monotone_history h).1
  simp [disconnect] at lt
  have ne : g.grant ≠ later.generation.grant := by omega
  have stale : g ≠ later.generation := fun eq => ne (congrArg Generation.grant eq)
  simp [active, current, allowed, granted, stale, ne]

theorem first_use (ok : allowed s g cs false) : s.connected := by
  simp [allowed, needsConfirmation] at ok
  exact ok.2.1

theorem examples :
    let s := connect initial []
    let off := disconnect s
    let again := connect off ["email"]
    ¬allowed initial initial.generation [] false ∧ allowed initial initial.generation [] true ∧
    s.connected ∧ allowed s s.generation [] false ∧
    ¬allowed s s.generation ["email"] false ∧
    ¬allowed off off.generation [] false ∧ allowed off off.generation [] true ∧
    ¬active again s.generation ∧ granted again off.generation = ["email"] ∧
    ¬active again ⟨0, 0⟩ ∧ ¬current initial ⟨0, 0⟩ := by decide

end Flint.Connection
