import Flint.UserData

/-!
The HTTP adapter validates ranges, folds case, reduces regional tags to their
primary language and converts q to thousandths. Unsupported and malformed ranges
have no language. The list remains in wire order. The model ranks it, applies
the explicit browser choice and records the language at mail enqueue time.
-/
namespace Flint.Localization

inductive Language where
  | ja | en | es | fr
  deriving DecidableEq

structure Range where
  language : Option Language
  q : Nat
  deriving DecidableEq

def score (r : Range) : Nat :=
  if r.language.isSome && r.q ≤ 1000 then r.q else 0

def quality (r : Option Range) : Nat :=
  (r.map score).getD 0

def best : List Range → Option Range
  | [] => none
  | h :: t =>
    let rest := best t
    if 0 < score h ∧ quality rest ≤ score h then some h else rest

def cookie : String → Option Language
  | "ja" => some .ja
  | "en" => some .en
  | "es" => some .es
  | "fr" => some .fr
  | _ => none

def resolve (choice : String) (rs : List Range) : Language :=
  (cookie choice <|> (best rs).bind Range.language).getD .en

theorem explicit_wins (rs : List Range) :
    resolve "ja" rs = .ja ∧ resolve "en" rs = .en ∧
    resolve "es" rs = .es ∧ resolve "fr" rs = .fr := by
  exact ⟨rfl, rfl, rfl, rfl⟩

theorem maximum (rs : List Range) (r : Range) (mem : r ∈ rs) :
    score r ≤ quality (best rs) := by
  induction rs with
  | nil => contradiction
  | cons h t ih =>
    simp only [best]
    have le : score r ≤ score h ∨ score r ≤ quality (best t) := by
      rcases List.mem_cons.mp mem with eq | tail
      · exact .inl (by simp [eq])
      · exact .inr (ih tail)
    split
    · change score r ≤ score h
      omega
    · omega

theorem chosen {rs : List Range} {winner : Range} (ok : best rs = some winner) :
    winner ∈ rs ∧ 0 < score winner ∧ winner.language.isSome = true := by
  induction rs with
  | nil => contradiction
  | cons h t ih =>
    simp only [best] at ok
    split at ok
    · cases ok
      have lang : winner.language.isSome = true := by
        cases h : winner.language <;> simp [score, h] at *
      exact ⟨List.mem_cons_self, by omega, lang⟩
    · obtain ⟨mem, pos, supported⟩ := ih ok
      exact ⟨List.mem_cons_of_mem _ mem, pos, supported⟩

theorem first_at_tie (h : Range) (t : List Range)
    (pos : 0 < score h) (tie : score h = quality (best t)) :
    best (h :: t) = some h := by
  simp only [best]
  split
  · rfl
  · omega

theorem fallback (rs : List Range) (choice : String) (absent : cookie choice = none)
    (invalid : ∀ r ∈ rs, score r = 0) : resolve choice rs = .en := by
  cases h : best rs with
  | none => simp [resolve, absent, h]
  | some r =>
    obtain ⟨mem, positive, _⟩ := chosen h
    rw [invalid r mem] at positive
    contradiction

theorem selection_examples :
    resolve "de" [⟨none, 1000⟩, ⟨some .ja, 700⟩, ⟨some .en, 500⟩] = .ja ∧
    resolve "" [⟨some .es, 800⟩, ⟨some .fr, 900⟩] = .fr ∧
    resolve "es" [⟨some .fr, 1000⟩] = .es ∧
    resolve "" [⟨some .ja, 0⟩, ⟨some .ja, 1001⟩] = .en ∧
    resolve "" [⟨some .en, 200⟩, ⟨some .ja, 500⟩, ⟨some .en, 500⟩] = .ja := by decide

/-- An opaque mail payload includes its recipient, purpose, link and expiry.
Only the template selection is in scope. A retry reuses this same record. -/
structure State where
  account : Account.State
  profile : UserData.Profile
  decision : Session.Decision
  language : Language
  outbox : List (Language × Nat)

inductive Event where
  | choose (language : Language)
  | enqueue (payload : Nat)

def step (s : State) : Event → State
  | .choose language => { s with language }
  | .enqueue payload => { s with outbox := (s.language, payload) :: s.outbox }

theorem presentation_only (s : State) (events : List Event) :
    let after := events.foldl step s
    after.account = s.account ∧ after.profile = s.profile ∧ after.decision = s.decision := by
  induction events generalizing s with
  | nil => exact ⟨rfl, rfl, rfl⟩
  | cons e t ih => cases e <;> exact ih _

theorem mail_snapshot (s : State) (payload : Nat) (events : List Event) :
    (s.language, payload) ∈ (events.foldl step (step s (.enqueue payload))).outbox := by
  suffices persists : ∀ initial : State, (s.language, payload) ∈ initial.outbox →
      (s.language, payload) ∈ (events.foldl step initial).outbox from
    persists _ List.mem_cons_self
  induction events with
  | nil => exact fun _ h => h
  | cons e t ih =>
    intro initial mem
    apply ih
    cases e with
    | choose => exact mem
    | enqueue => exact List.mem_cons_of_mem _ mem

end Flint.Localization
