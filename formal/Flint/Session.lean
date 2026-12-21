import Std

/-!
Pre-interaction SSO for an approved, enabled client. Only a session bound to
this browser and a current account epoch is passed as `some`. Times are seconds.
The caller resolves requested personal claims and loads approval and consent
for this issuer, client and account. An interaction never grants access by itself.
-/
namespace Flint.Session

structure Limits where
  idle : Nat
  lifetime : Nat

/-- Snapshot the issuing deployment's limits with the session. A later
configuration change cannot give a stored session a new expiry policy. -/
structure Browser where
  authTime : Nat
  lastActivity : Nat
  limits : Limits

inductive Prompt where
  | silent | login | consent | selectAccount
  deriving DecidableEq

structure Request where
  prompts : List Prompt := []
  maxAge : Option Nat := none
  scopes : List String := ["openid"]
  personal : List String := []
  termsRequired : Bool := false -- guarded issuer state, not an HTTP parameter

/-- The initial web profile has a closed set of personal claims. The resolved
list can be narrower than the scopes, but cannot acquire a claim via approval
or consent alone. UserInfo checks the same mapping against its typed claims. -/
def claimScope : String → Option String
  | "email" | "email_verified" => some "email"
  | "nickname" | "picture" | "locale" | "zoneinfo" => some "profile"
  | _ => none

def supported (scope : String) : Bool :=
  ["openid", "email", "profile", "offline_access", "api"].contains scope

def inScope (scopes : List String) (claim : String) : Bool :=
  (claimScope claim).any scopes.contains

structure Policy where
  approvedScopes : List String
  approvedClaims : List String
  needsConfirmation : Bool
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

def fresh (now : Nat) (b : Browser) (maxAge : Option Nat) : Bool :=
  decide (b.authTime ≤ b.lastActivity ∧ b.lastActivity ≤ now ∧
    now < b.lastActivity + b.limits.idle ∧ now < b.authTime + b.limits.lifetime) &&
  match maxAge with
  | none => true
  | some age => decide (0 < age ∧ now ≤ b.authTime + age)

/-- Caller supplies an authenticated activity on the same live binding.
Check the old deadlines before advancing the idle clock. -/
def activity (now : Nat) (b : Browser) : Option Browser :=
  if fresh now b none then some {b with lastActivity := now} else none

theorem activity_preserves {now : Nat} {before after : Browser}
    (ok : activity now before = some after) :
    before.lastActivity ≤ now ∧ after.lastActivity = now ∧
    after.authTime = before.authTime ∧ after.limits = before.limits := by
  simp [activity, fresh] at ok
  obtain ⟨valid, rfl⟩ := ok
  simp [valid]

/-- `silent` is the parsed OIDC prompt value `none`. A successful reuse
returns the original authentication time, even when activity extends idle time. -/
def evaluate (now : Nat) (p : Policy) (r : Request)
    (browser : Option Browser) : Decision :=
  let silent := r.prompts.contains .silent
  if silent && r.prompts.any (· != .silent) then .reject .invalid_request
  else if !r.scopes.contains "openid" || !r.scopes.all p.approvedScopes.contains ||
      !r.scopes.all supported then
    .reject .invalid_scope
  else if !r.personal.all p.approvedClaims.contains || !r.personal.all (inScope r.scopes) then
    .reject .access_denied
  else
    let login := if silent then Decision.reject .login_required else .interact .login
    match browser with
    | none => login
    | some s =>
      if r.prompts.contains .login || !fresh now s r.maxAge then login
      else if r.prompts.contains .selectAccount then .interact .selectAccount
      else if r.prompts.contains .consent || p.needsConfirmation || !r.personal.all p.consented.contains ||
          r.termsRequired || r.scopes.contains "offline_access" || r.scopes.contains "api" then
        if silent then .reject .consent_required else .interact .consent
      else .reuse s.authTime

variable {now t : Nat} {p : Policy} {r : Request} {b : Option Browser}

theorem silent_no_ui (h : Prompt.silent ∈ r.prompts) (c : Challenge) :
    evaluate now p r b ≠ .interact c := by
  cases b <;> simp [evaluate, h]
  all_goals repeat' split
  all_goals grind

theorem reuse_policy (ok : evaluate now p r b = .reuse t) :
    "openid" ∈ r.scopes ∧ (∀ s ∈ r.scopes, s ∈ p.approvedScopes) ∧
    (∀ c ∈ r.personal, c ∈ p.approvedClaims) ∧
    (p.needsConfirmation = false ∧ ∀ c ∈ r.personal, c ∈ p.consented) ∧
    Prompt.login ∉ r.prompts ∧ Prompt.selectAccount ∉ r.prompts ∧
    Prompt.consent ∉ r.prompts ∧
    ∃ session, b = some session ∧ session.authTime = t ∧ fresh now session r.maxAge := by
  cases b <;> simp [evaluate] at ok ⊢
  all_goals repeat' split at ok
  all_goals simp_all

theorem unconnected_requires_consent (ended : p.needsConfirmation = true) :
    evaluate now p r b ≠ .reuse t := by
  intro ok
  have := (reuse_policy ok).2.2.2.1.1
  simp_all

theorem explicit_approval (need : r.termsRequired ∨ "api" ∈ r.scopes ∨ "offline_access" ∈ r.scopes) :
    evaluate now p r b ≠ .reuse t := by
  cases b <;> simp [evaluate]
  all_goals repeat' split
  all_goals grind

theorem reuse_deadlines (ok : evaluate now p r b = .reuse t) :
    (∀ s, b = some s → now < t + s.limits.lifetime ∧ now < s.lastActivity + s.limits.idle) ∧
    (∀ age, r.maxAge = some age → 0 < age ∧ now ≤ t + age) := by
  obtain ⟨_, _, _, _, _, _, _, s, rfl, rfl, valid⟩ := reuse_policy ok
  cases h : r.maxAge <;> simp [fresh, h] at valid ⊢ <;> grind

theorem expired_stays_expired {s : Browser} {later : Nat}
    (expired : s.lastActivity + s.limits.idle ≤ now ∨ s.authTime + s.limits.lifetime ≤ now)
    (after : now ≤ later) (p : Policy) (r : Request) (t : Nat) :
    activity later s = none ∧ evaluate later p r (some s) ≠ .reuse t := by
  have closed : fresh later s none = false := by
    simp [fresh]
    omega
  refine ⟨by simp [activity, closed], ?_⟩
  intro ok
  obtain ⟨_, _, _, _, _, _, _, _, eq, auth, _⟩ := reuse_policy ok
  cases eq
  obtain ⟨absolute, idle⟩ := (reuse_deadlines ok).1 s rfl
  omega

theorem reuse_scoped (ok : evaluate now p r b = .reuse t) :
    (∀ s ∈ r.scopes, supported s = true) ∧
    ∀ c ∈ r.personal, ∃ s ∈ r.scopes, claimScope c = some s := by
  simp only [evaluate] at ok
  split at ok
  · contradiction
  split at ok
  · contradiction
  next scopes =>
    split at ok
    · contradiction
    next claims =>
      simp at scopes claims
      refine ⟨scopes.2, ?_⟩
      intro c member
      have bound := claims.2 c member
      cases h : claimScope c <;> simp [inScope, h] at bound ⊢
      exact bound

theorem retired_claim_excluded (ok : evaluate now p r b = .reuse t) :
    "preferred_username" ∉ r.personal := by
  intro old
  obtain ⟨_, _, mapped⟩ := (reuse_scoped ok).2 _ old
  contradiction

theorem reauthentication_blocks_reuse
    (force : Prompt.login ∈ r.prompts ∨ r.maxAge = some 0) :
    evaluate now p r b ≠ .reuse t := by
  intro ok
  rcases force with login | zero
  · obtain ⟨_, _, _, _, noLogin, _⟩ := reuse_policy ok
    exact noLogin login
  · exact Nat.lt_irrefl 0 ((reuse_deadlines ok).2 0 zero).1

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

private def client : Policy := ⟨["openid", "email"], ["email"], false, []⟩
private def request : Request :=
  { prompts := [.silent], scopes := ["openid", "email"], personal := ["email"] }
private def active : Option Browser := some ⟨100, 115, ⟨10, 100⟩⟩

-- Every client needs consent for personal details, including with a fresh session.
example : evaluate 120 { client with needsConfirmation := true } { prompts := [.silent] } active =
    .reject .consent_required := by decide
example : evaluate 120 { client with needsConfirmation := true } {} active =
    .interact .consent := by decide
example : evaluate 120 client request active = .reject .consent_required := by decide
example : evaluate 120 client { request with prompts := [] } active =
    .interact .consent := by decide
example : evaluate 120 client { request with personal := ["name"] } active =
    .reject .access_denied := by decide
example : evaluate 120 client { scopes := ["openid", "profile"] } active =
    .reject .invalid_scope := by decide
example : evaluate 120 { client with consented := ["email"] }
    { request with maxAge := some 20 } active = .reuse 100 := by decide
example : evaluate 120 client { request with maxAge := some 19 } active =
    .reject .login_required := by decide
example : evaluate 120 client { prompts := [.silent, .login] } active =
    .reject .invalid_request := by decide
example : evaluate 120 client { prompts := [.login] } active = .interact .login := by decide
example : evaluate 100 client { maxAge := some 0 } (some ⟨100, 100, ⟨10, 100⟩⟩) =
    .interact .login := by decide
-- At either timeout boundary the session is already expired.
example : evaluate 125 client {} active = .interact .login := by decide
example : evaluate 120 client {} (some ⟨100, 115, ⟨10, 20⟩⟩) = .interact .login := by decide

theorem scope_examples :
    let approved : Policy := ⟨["openid", "email", "phone"], ["email", "phone_number"],
      false, ["email", "phone_number"]⟩
    evaluate 120 approved {personal := ["email"]} active = .reject .access_denied ∧
    evaluate 120 approved {scopes := ["openid","phone"]} active = .reject .invalid_scope ∧
    evaluate 120 approved {request with personal := ["phone_number"]} active =
      .reject .access_denied ∧
    evaluate 120 approved request active = .reuse 100 := by decide

end Scenarios

end Flint.Session
