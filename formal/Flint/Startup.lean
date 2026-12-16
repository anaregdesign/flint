import Flint.Session

/-!
The Go boundary supplies the arguments after the executable and the two
environment values in whole seconds. A missing value, invalid syntax
(including a decimal component) or overflow becomes none.
-/
namespace Flint.Startup

structure Environment where
  idle : Option Nat
  lifetime : Option Nat

def load (args : List String) (env : Environment) : Option Session.Limits :=
  match args, env.idle, env.lifetime with
  | [], some idle, some lifetime =>
    if 0 < idle ∧ 0 < lifetime then some ⟨idle, lifetime⟩ else none
  | _, _, _ => none

theorem arguments_rejected (arg : String) (rest : List String) (env : Environment) :
    load (arg :: rest) env = none := by
  rfl

variable {args : List String} {env : Environment} {limits : Session.Limits}

theorem load_iff :
    load args env = some limits ↔
      args = [] ∧ env.idle = some limits.idle ∧ env.lifetime = some limits.lifetime ∧
      0 < limits.idle ∧ 0 < limits.lifetime := by
  cases limits
  unfold load
  split <;> simp_all <;> grind

theorem reuse_within_environment {now t : Nat} {p : Session.Policy}
    {r : Session.Request} {b : Session.Browser}
    (loaded : load args env = some limits)
    (reused : Session.evaluate now limits p r (some b) = .reuse t) :
    ∃ idle lifetime, env.idle = some idle ∧ env.lifetime = some lifetime ∧
      now < b.lastActivity + idle ∧ now < t + lifetime := by
  obtain ⟨_, hi, hl, _⟩ := load_iff.mp loaded
  obtain ⟨absolute, activity, _⟩ := Session.reuse_deadlines reused
  exact ⟨limits.idle, limits.lifetime, hi, hl, activity b rfl, absolute⟩

end Flint.Startup
