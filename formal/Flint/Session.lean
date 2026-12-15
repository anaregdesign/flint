import Std

/-!
Pre-interaction SSO for an approved, enabled client. Only a session bound to
this browser and a current account epoch is passed as `some`. Times are seconds.
The caller resolves requested personal claims and loads approval and consent
for this issuer, client and account. An interaction never grants access by itself.
-/
namespace Flint.Session

structure Browser where
  authTime : Nat
  lastActivity : Nat

structure Limits where
  idle : Nat
  lifetime : Nat

inductive Prompt where
  | silent | login | consent | selectAccount
  deriving DecidableEq

structure Request where
  prompts : List Prompt := []
  maxAge : Option Nat := none
  scopes : List String := ["openid"]
  personal : List String := []

structure Policy where
  approvedScopes : List String
  approvedClaims : List String
  thirdParty : Bool
  consented : List String

inductive Challenge where
  | login | consent | selectAccount
  deriving DecidableEq

inductive Error where
  | invalid_request | invalid_scope | access_denied | login_required | consent_required
  deriving DecidableEq

inductive Decision where
  | reject (error : Error)
  | interact (challenge : Challenge)
  | reuse (authTime : Nat)
  deriving DecidableEq

def fresh (now : Nat) (limits : Limits) (b : Browser) (maxAge : Option Nat) : Bool :=
  decide (b.authTime ≤ b.lastActivity ∧ b.lastActivity ≤ now ∧
    now < b.lastActivity + limits.idle ∧ now < b.authTime + limits.lifetime) &&
  match maxAge with
  | none => true
  | some age => decide (0 < age ∧ now ≤ b.authTime + age)

/-- `silent` is the parsed OIDC prompt value `none`. A successful reuse
returns the original authentication time, even when activity extends idle time. -/
def evaluate (now : Nat) (limits : Limits) (p : Policy) (r : Request)
    (browser : Option Browser) : Decision :=
  let silent := r.prompts.contains .silent
  if silent && r.prompts.any (· != .silent) then .reject .invalid_request
  else if !r.scopes.contains "openid" || !r.scopes.all p.approvedScopes.contains then
    .reject .invalid_scope
  else if !r.personal.all p.approvedClaims.contains then .reject .access_denied
  else
    let login := if silent then Decision.reject .login_required else .interact .login
    match browser with
    | none => login
    | some s =>
      if r.prompts.contains .login || !fresh now limits s r.maxAge then login
      else if r.prompts.contains .selectAccount then .interact .selectAccount
      else if r.prompts.contains .consent || (p.thirdParty && !r.personal.all p.consented.contains) then
        if silent then .reject .consent_required else .interact .consent
      else .reuse s.authTime

variable {now t : Nat} {limits : Limits} {p : Policy} {r : Request} {b : Option Browser}

theorem silent_no_ui (h : Prompt.silent ∈ r.prompts) (c : Challenge) :
    evaluate now limits p r b ≠ .interact c := by
  cases b <;> simp [evaluate, h]
  all_goals repeat' split
  all_goals grind

theorem reuse_policy (ok : evaluate now limits p r b = .reuse t) :
    "openid" ∈ r.scopes ∧ (∀ s ∈ r.scopes, s ∈ p.approvedScopes) ∧
    (∀ c ∈ r.personal, c ∈ p.approvedClaims) ∧
    (p.thirdParty = true → ∀ c ∈ r.personal, c ∈ p.consented) ∧
    Prompt.login ∉ r.prompts ∧ Prompt.selectAccount ∉ r.prompts ∧
    Prompt.consent ∉ r.prompts ∧
    ∃ session, b = some session ∧ session.authTime = t ∧ fresh now limits session r.maxAge := by
  cases b <;> simp [evaluate] at ok ⊢
  all_goals repeat' split at ok
  all_goals simp_all

theorem reuse_deadlines (ok : evaluate now limits p r b = .reuse t) :
    now < t + limits.lifetime ∧
    (∀ s, b = some s → now < s.lastActivity + limits.idle) ∧
    (∀ age, r.maxAge = some age → 0 < age ∧ now ≤ t + age) := by
  obtain ⟨_, _, _, _, _, _, _, s, rfl, rfl, valid⟩ := reuse_policy ok
  cases h : r.maxAge <;> simp [fresh, h] at valid ⊢ <;> grind

theorem reauthentication_blocks_reuse
    (force : Prompt.login ∈ r.prompts ∨ r.maxAge = some 0) :
    evaluate now limits p r b ≠ .reuse t := by
  intro ok
  rcases force with login | zero
  · obtain ⟨_, _, _, _, noLogin, _⟩ := reuse_policy ok
    exact noLogin login
  · exact Nat.lt_irrefl 0 ((reuse_deadlines ok).2.2 0 zero).1

/-- A verification key's retention bound covers every ID token signed with
it. The operator supplies a new, distinct key ID. This models the published
key set during routine rotation, not signature checking or emergency removal. -/
structure Key where
  kid : Nat
  retainUntil : Nat

def rotate (now : Nat) (newKey : Key) (published : List Key) : List Key :=
  newKey :: published.filter fun k => now < k.retainUntil

theorem rotation_keeps_live_key {old : Key} {published : List Key} {expiry : Nat}
    (newKey : Key) (known : old ∈ published) (live : now < expiry)
    (bound : expiry ≤ old.retainUntil) : old ∈ rotate now newKey published := by
  apply List.mem_cons_of_mem
  exact List.mem_filter.mpr ⟨known, decide_eq_true (Nat.lt_of_lt_of_le live bound)⟩

section Scenarios

private def client : Policy := ⟨["openid", "email"], ["email"], true, []⟩
private def request : Request :=
  { prompts := [.silent], scopes := ["openid", "email"], personal := ["email"] }
private def active : Option Browser := some ⟨100, 115⟩

-- A new third-party client needs consent even when a fresh browser session exists.
example : evaluate 120 ⟨10, 100⟩ client request active = .reject .consent_required := by decide
example : evaluate 120 ⟨10, 100⟩ client { request with prompts := [] } active =
    .interact .consent := by decide
example : evaluate 120 ⟨10, 100⟩ client { request with personal := ["name"] } active =
    .reject .access_denied := by decide
example : evaluate 120 ⟨10, 100⟩ client { scopes := ["openid", "profile"] } active =
    .reject .invalid_scope := by decide
example : evaluate 120 ⟨10, 100⟩ { client with consented := ["email"] }
    { request with maxAge := some 20 } active = .reuse 100 := by decide
example : evaluate 120 ⟨10, 100⟩ client { request with maxAge := some 19 } active =
    .reject .login_required := by decide
example : evaluate 120 ⟨10, 100⟩ client { prompts := [.silent, .login] } active =
    .reject .invalid_request := by decide
example : evaluate 120 ⟨10, 100⟩ client { prompts := [.login] } active = .interact .login := by decide
example : evaluate 100 ⟨10, 100⟩ client { maxAge := some 0 } (some ⟨100, 100⟩) =
    .interact .login := by decide
-- At either timeout boundary the session is already expired.
example : evaluate 125 ⟨10, 100⟩ client {} active = .interact .login := by decide
example : evaluate 120 ⟨10, 20⟩ client {} active = .interact .login := by decide

end Scenarios

end Flint.Session
