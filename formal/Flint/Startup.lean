import Flint.Session

/-!
The Go boundary supplies the arguments after the executable and the two
session limits in whole seconds. A missing duration, invalid syntax
(including a decimal component) or overflow becomes none. For the database
only an absent environment variable becomes none. Empty input stays present.
-/
namespace Flint.Startup

structure Environment where
  idle : Option Nat
  lifetime : Option Nat
  database : Option String

structure Runtime where
  limits : Session.Limits
  database : String

/-- Flashlight uses the canonical Hitch Keyspace grammar. Every permitted
character occupies exactly one byte. Names are case sensitive. -/
def validDatabase (name : String) : Bool :=
  match name.toList with
  | [] => false
  | first :: rest =>
    first.isAlphanum && rest.length ≤ 63 &&
      rest.all (fun c => c.isAlphanum || ['.', '_', '/', '-'].contains c)

/-- Go time.Duration is a signed 64-bit count of nanoseconds. -/
def maxSeconds : Nat := (2^63 - 1) / 1000000000

def load (args : List String) (env : Environment) : Option Runtime :=
  match args, env.idle, env.lifetime, env.database with
  | [], some idle, some lifetime, some db =>
    if 0 < idle ∧ idle ≤ maxSeconds ∧ 0 < lifetime ∧ lifetime ≤ maxSeconds ∧
        validDatabase db then
      some ⟨⟨idle, lifetime⟩, db⟩ else none
  | _, _, _, _ => none

theorem arguments_rejected (arg : String) (rest : List String) (env : Environment) :
    load (arg :: rest) env = none := by
  rfl

variable {args : List String} {env : Environment} {limits : Session.Limits} {db : String}

theorem load_iff :
    load args env = some ⟨limits, db⟩ ↔
      args = [] ∧ env.idle = some limits.idle ∧ env.lifetime = some limits.lifetime ∧
      0 < limits.idle ∧ limits.idle ≤ maxSeconds ∧
      0 < limits.lifetime ∧ limits.lifetime ≤ maxSeconds ∧
      env.database = some db ∧ validDatabase db := by
  cases limits
  unfold load
  split <;> simp_all <;> grind

theorem duration_boundaries :
    maxSeconds = 9223372036 ∧
    (load [] ⟨some 9223372036, some 1, some "flint"⟩).isSome ∧
    (load [] ⟨some 9223372037, some 1, some "flint"⟩).isNone ∧
    (load [] ⟨some 1, some 9223372037, some "flint"⟩).isNone := by decide

theorem invalid_database {raw : String} (present : env.database = some raw)
    (invalid : validDatabase raw = false) : load args env = none := by
  unfold load
  simp [present]
  split <;> simp_all

theorem missing_database (absent : env.database = none) : load args env = none := by
  unfold load
  simp [absent]

theorem database_examples :
    let selected := fun raw => (load [] ⟨some 1, some 1, raw⟩).map Runtime.database
    selected none = none ∧ selected (some "flint") = some "flint" ∧ selected (some "ID.Abs-1/x_y") = some "ID.Abs-1/x_y" ∧
    selected (some "") = none ∧ selected (some "-id") = none ∧
    selected (some "id ") = none ∧ selected (some "id猫") = none ∧
    validDatabase (String.ofList (List.replicate 64 '0')) ∧
    ¬validDatabase (String.ofList (List.replicate 65 '0')) := by decide

theorem reuse_within_environment {now t : Nat} {p : Session.Policy}
    {r : Session.Request} {b : Session.Browser}
    (loaded : load args env = some ⟨b.limits, db⟩)
    (reused : Session.evaluate now p r (some b) = .reuse t) :
    ∃ idle lifetime, env.idle = some idle ∧ env.lifetime = some lifetime ∧
      now < b.lastActivity + idle ∧ now < t + lifetime := by
  obtain ⟨_, hi, hl, _⟩ := load_iff.mp loaded
  obtain ⟨absolute, activity⟩ := (Session.reuse_deadlines reused).1 b rfl
  exact ⟨b.limits.idle, b.limits.lifetime, hi, hl, activity, absolute⟩

end Flint.Startup
