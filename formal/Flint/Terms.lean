import Flint.Administration
import Flint.Localization

/-!
Each translation maps to a validated plain text document. A custom edition
includes its own fallback, so it cannot mix with the bundled templates.
The checked storage revision represents a fresh nonce, including on reset.
-/
namespace Flint.Terms
open Localization

structure Edition where
  fallback : Language
  texts : Language → Option String
  valid : (texts fallback).isSome

abbrev Publication := Option Edition

def display (standard : Language → String) (publication : Publication)
    (lang : Language) : Language × String :=
  match publication with
  | none => (lang, standard lang)
  | some e =>
    match e.texts lang with
    | some text => (lang, text)
    | none => (e.fallback, (e.texts e.fallback).get e.valid)

theorem initial_language (standard : Language → String) (lang : Language) :
    display standard none lang = (lang, standard lang) := rfl

theorem same_edition (standard : Language → String) (e : Edition) (lang : Language) :
    let (actual, text) := display standard (some e) lang
    e.texts actual = some text ∧ (actual = lang ∨ (e.texts lang = none ∧ actual = e.fallback)) := by
  cases h : e.texts lang with
  | some text => simp [display, h]
  | none =>
    simp [display, h, Option.some_get]

structure State where
  history : Nat
  revision : Nat
  publication : Publication
  proof : Option Administration.Proof
  audit : List Nat

def save (s : State) (r : Administration.Request) (seen : Nat)
    (value : Publication) : Option State := do
  if r.history = s.history ∧ seen = s.revision then
    let remaining ← Administration.consume r s.proof
    pure { s with revision := s.revision + 1, publication := value,
                  proof := remaining, audit := r.user.id :: s.audit }
  else none

variable {s t : State} {r : Administration.Request} {seen : Nat} {value : Publication}

theorem guarded_publication (ok : save s r seen value = some t) :
    r.history = s.history ∧ seen = s.revision ∧
    Administration.consume r s.proof = some t.proof ∧ t.publication = value ∧
    t.audit = r.user.id :: s.audit ∧ t.revision = s.revision + 1 := by
  unfold save at ok
  split at ok
  · rename_i guard
    obtain ⟨proof, consumed, eq⟩ := Option.bind_eq_some_iff.mp ok
    cases eq
    exact ⟨guard.1, guard.2, consumed, rfl, rfl, rfl⟩
  · contradiction

theorem no_reuse (ok : save s r seen value = some t)
    (next : Administration.Request) (other : Publication) (fresh : Administration.Proof) :
    Administration.permits r ∧ Administration.consume next t.proof = none ∧
    save { t with proof := some fresh } next seen other = none := by
  obtain ⟨_, same, proof, _, _, advanced⟩ := guarded_publication ok
  exact ⟨(Administration.fresh_proof proof).1, Administration.no_reuse proof next,
    by simp [save, same, advanced]⟩

theorem can_publish (s : State) (r : Administration.Request) (value : Publication)
    (same : r.history = s.history) (ok : Administration.consume r s.proof = some none) :
    ∃ t, save s r s.revision value = some t ∧ t.publication = value := by
  simp [save, same, ok]

end Flint.Terms
