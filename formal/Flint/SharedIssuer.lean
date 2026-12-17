/-!
The service index and validated principal identify one membership. The issuer
does not own that row. UserInfo evidence is verified upstream and its time
is the instant the RP started the request (including network latency).
-/
namespace Flint.SharedIssuer

inductive Membership where
  | visitor | member | restricted | left
  deriving DecidableEq
inductive Action where
  | login | join | leave | restrict
  deriving DecidableEq

def step (state : Membership) (action : Action) : Membership :=
  match action, state with
  | .join, .visitor | .join, .left => .member
  | .leave, .member => .left
  | .restrict, _ => .restricted
  | _, _ => state

def update (rows : Nat → Membership) (service : Nat) (action : Action) (i : Nat) :=
  if i = service then step (rows i) action else rows i

theorem login_preserves (s : Membership) : step s .login = s := by cases s <;> rfl

theorem only_explicit_join {s : Membership} {a : Action}
    (before : s ≠ .member) (after : step s a = .member) : a = .join := by
  cases s <;> cases a <;> simp_all [step]

theorem restricted_stays (actions : List Action) :
    actions.foldl step .restricted = .restricted := by
  induction actions with
  | nil => rfl
  | cons a tail ih => cases a <;> exact ih

theorem service_isolation (rows : Nat → Membership) (a : Action) {i j : Nat} (other : j ≠ i) :
    update rows i a j = rows j := by simp [update, other]

structure Observation where
  issuer : String
  subject : String
  started : Nat
  expires : Nat
  /-- True only for a new check on this protected request. -/
  fresh : Bool

def allow (issuer subject : String) (now : Nat) (write : Bool)
    (evidence : Option Observation) : Bool :=
  match evidence with
  | none => false
  | some e =>
    e.issuer == issuer && e.subject == subject && !subject.isEmpty &&
      e.started ≤ now && now < e.started + 60 && now < e.expires && (!write || e.fresh)

variable {iss sub : String} {now cut : Nat} {e : Observation} {write : Bool}

theorem exact_evidence (ok : allow iss sub now write (some e)) :
    e.issuer = iss ∧ e.subject = sub ∧ sub ≠ "" ∧ e.started ≤ now ∧
    now < e.started + 60 ∧ now < e.expires ∧ (write → e.fresh) := by
  simp [allow, Bool.or_eq_true] at ok
  grind

/-- The last old success started by the time of a durable cut. The bound
holds even if its reply is delayed until after the cut. -/
theorem cutoff (prior : e.started ≤ cut) (late : cut + 60 ≤ now) :
    allow iss sub now write (some e) = false := by
  apply Bool.eq_false_iff.mpr
  intro h
  have early := (exact_evidence h).2.2.2.2.1
  omega

theorem unavailable (issuer subject : String) (time : Nat) (mutation : Bool) :
    allow issuer subject time mutation none = false := by rfl

theorem boundary_examples :
    let e : Observation := ⟨"id", "account", 10, 300, false⟩
    allow "id" "account" 69 false (some e) ∧
    ¬allow "id" "account" 70 false (some e) ∧
    ¬allow "id" "account" 11 true (some e) ∧
    allow "id" "account" 11 true (some {e with fresh := true}) ∧
    ¬allow "id" "other" 11 false (some e) ∧
    ¬allow "other" "account" 11 false (some e) ∧
    ¬allow "id" "account" 11 false (some {e with expires := 11}) := by decide

/-- Email verification and recovery stay in the original browser transaction
only after an independent login with valid browser and client bindings. -/
def resume (bound live authenticated : Bool) : Bool := bound && live && authenticated

theorem browser_binding {bound live authenticated : Bool} :
    resume bound live authenticated = true ↔ bound ∧ live ∧ authenticated := by
  simp [resume, and_assoc]

/-- The old binary reads the original history field. The new format leaves
that field empty. A restore also checks a nonempty previous history. -/
structure Marker where
  issuer : String
  legacy : String
  current : String
  deriving DecidableEq

def migrate (m : Marker) (issuer history : String) (reserved : Bool) : Option Marker :=
  if m.issuer = issuer ∧ m.legacy = history ∧ history ≠ "" ∧ m.current = "" ∧ reserved then
    some ⟨issuer, "", history⟩
  else none

theorem upgrade_fence {old next : Marker} {issuer history : String} {reserved : Bool}
    (ok : migrate old issuer history reserved = some next) :
    next.issuer = old.issuer ∧ next.current = old.legacy ∧ reserved ∧
    ∀ h : String, h ≠ "" → next.legacy ≠ h := by
  unfold migrate at ok
  split at ok <;> grind

end Flint.SharedIssuer
