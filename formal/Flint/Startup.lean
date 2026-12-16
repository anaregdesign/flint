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

/-- Go time.Duration is a signed 64-bit count of nanoseconds. -/
def maxSeconds : Nat := (2^63 - 1) / 1000000000

def load (args : List String) (env : Environment) : Option Session.Limits :=
  match args, env.idle, env.lifetime with
  | [], some idle, some lifetime =>
    if 0 < idle ∧ idle ≤ maxSeconds ∧ 0 < lifetime ∧ lifetime ≤ maxSeconds then
      some ⟨idle, lifetime⟩ else none
  | _, _, _ => none

theorem arguments_rejected (arg : String) (rest : List String) (env : Environment) :
    load (arg :: rest) env = none := by
  rfl

variable {args : List String} {env : Environment} {limits : Session.Limits}

theorem load_iff :
    load args env = some limits ↔
      args = [] ∧ env.idle = some limits.idle ∧ env.lifetime = some limits.lifetime ∧
      0 < limits.idle ∧ limits.idle ≤ maxSeconds ∧
      0 < limits.lifetime ∧ limits.lifetime ≤ maxSeconds := by
  cases limits
  unfold load
  split <;> simp_all <;> grind

theorem duration_boundaries :
    maxSeconds = 9223372036 ∧
    (load [] ⟨some 9223372036, some 1⟩).isSome ∧
    (load [] ⟨some 9223372037, some 1⟩).isNone ∧
    (load [] ⟨some 1, some 9223372037⟩).isNone := by decide

theorem reuse_within_environment {now t : Nat} {p : Session.Policy}
    {r : Session.Request} {b : Session.Browser}
    (loaded : load args env = some b.limits)
    (reused : Session.evaluate now p r (some b) = .reuse t) :
    ∃ idle lifetime, env.idle = some idle ∧ env.lifetime = some lifetime ∧
      now < b.lastActivity + idle ∧ now < t + lifetime := by
  obtain ⟨_, hi, hl, _⟩ := load_iff.mp loaded
  obtain ⟨absolute, activity⟩ := (Session.reuse_deadlines reused).1 b rfl
  exact ⟨b.limits.idle, b.limits.lifetime, hi, hl, activity, absolute⟩

end Flint.Startup
