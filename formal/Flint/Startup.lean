import Flint.Carabiner
import Flint.Session

/-!
The Go boundary supplies the arguments after the executable and the two
session limits in whole seconds. A missing duration, invalid syntax
(including a decimal component) or overflow becomes none. For the Namespace
only an absent environment variable becomes none. Empty input stays present.
-/
namespace Flint.Startup

structure Environment where
  idle : Option Nat
  lifetime : Option Nat
  namespaceName : Option String

structure Runtime where
  limits : Session.Limits
  namespaceName : String

/-- Go time.Duration is a signed 64-bit count of nanoseconds. -/
def maxSeconds : Nat := (2^63 - 1) / 1000000000

def load (args : List String) (env : Environment) : Option Runtime :=
  match args, env.idle, env.lifetime, env.namespaceName with
  | [], some idle, some lifetime, some ns =>
    if 0 < idle ∧ idle ≤ maxSeconds ∧ 0 < lifetime ∧ lifetime ≤ maxSeconds ∧
        Carabiner.validName ns then
      some ⟨⟨idle, lifetime⟩, ns⟩ else none
  | _, _, _, _ => none

theorem arguments_rejected (arg : String) (rest : List String) (env : Environment) :
    load (arg :: rest) env = none := by
  rfl

variable {args : List String} {env : Environment} {limits : Session.Limits} {ns : String}

theorem load_iff :
    load args env = some ⟨limits, ns⟩ ↔
      args = [] ∧ env.idle = some limits.idle ∧ env.lifetime = some limits.lifetime ∧
      0 < limits.idle ∧ limits.idle ≤ maxSeconds ∧
      0 < limits.lifetime ∧ limits.lifetime ≤ maxSeconds ∧
      env.namespaceName = some ns ∧ Carabiner.validName ns := by
  cases limits
  unfold load
  split <;> simp_all <;> grind

theorem duration_boundaries :
    maxSeconds = 9223372036 ∧
    (load [] ⟨some 9223372036, some 1, some "flint"⟩).isSome ∧
    (load [] ⟨some 9223372037, some 1, some "flint"⟩).isNone ∧
    (load [] ⟨some 1, some 9223372037, some "flint"⟩).isNone := by decide

theorem invalid_namespace {raw : String} (present : env.namespaceName = some raw)
    (invalid : Carabiner.validName raw = false) : load args env = none := by
  unfold load
  simp [present]
  split <;> simp_all

theorem missing_namespace (absent : env.namespaceName = none) : load args env = none := by
  unfold load
  simp [absent]

theorem namespace_examples :
    let selected := fun raw => (load [] ⟨some 1, some 1, raw⟩).map Runtime.namespaceName
    selected none = none ∧ selected (some "flint") = some "flint" ∧ selected (some "flint-dev") = some "flint-dev" ∧
    selected (some "flashlight.flint") = none ∧
    selected (some "") = none ∧ selected (some "-id") = none ∧
    selected (some "id ") = none ∧ selected (some "id猫") = none ∧
    Carabiner.validName (String.ofList (List.replicate 53 'a')) ∧
    ¬Carabiner.validName (String.ofList (List.replicate 54 'a')) := by decide

theorem reuse_within_environment {now t : Nat} {p : Session.Policy}
    {r : Session.Request} {b : Session.Browser}
    (loaded : load args env = some ⟨b.limits, ns⟩)
    (reused : Session.evaluate now p r (some b) = .reuse t) :
    ∃ idle lifetime, env.idle = some idle ∧ env.lifetime = some lifetime ∧
      now < b.lastActivity + idle ∧ now < t + lifetime := by
  obtain ⟨_, hi, hl, _⟩ := load_iff.mp loaded
  obtain ⟨absolute, activity⟩ := (Session.reuse_deadlines reused).1 b rfl
  exact ⟨b.limits.idle, b.limits.lifetime, hi, hl, activity, absolute⟩

end Flint.Startup
