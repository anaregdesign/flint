import Flint.Session
import Flint.Apply

/-!
An authorized administration read uses a bounded sequence of discovery calls.
Only guarded primary records contribute output. The cursor model starts after
authenticated decryption. A stable scan is assumed only for the offline upgrade.
-/
namespace Flint.AdminStorage

inductive View where
  | accounts | sessions | audit | mail | dashboard
  deriving DecidableEq

/-- Filter is an abstract injective encoding of all normalized query options. -/
structure Scope where
  issuer : String
  history : Nat
  viewer : Nat
  viewerSession : Nat
  view : View
  filter : String
  deriving DecidableEq

structure Cursor where
  scope : Scope
  position : String

def resume (authorized : Bool) (current : Scope) (c : Cursor) : Option String :=
  if authorized && decide (current = c.scope) then some c.position else none

theorem resume_bound {authorized : Bool} {current : Scope} {c : Cursor} {position : String}
    (ok : resume authorized current c = some position) :
    authorized = true ∧ current = c.scope ∧ c.position = position := by
  simpa [resume, and_assoc] using ok

/-- The mail view and the mixed dashboard may guard three keys per candidate
(message, account, link). A filtered session list reads one owner. -/
def candidateLimit : View → Nat
  | .dashboard | .mail => 7
  | _ => 20

def guardCost : View → Nat → Nat
  | .dashboard, n | .mail, n => 3 * n
  | .sessions, n => n + 1
  | _, n => n

theorem guard_budget {view : View} {n wrapper : Nat}
    (bounded : n ≤ candidateLimit view) (overhead : wrapper ≤ 9) :
    guardCost view n + wrapper ≤ 32 := by
  cases view <;> simp [candidateLimit, guardCost] at * <;> omega

/-- Eight distinct messages and their separate accounts and links can exceed
the transaction budget even with no further per-candidate reads. -/
theorem mail_budget_boundary :
    guardCost .mail (candidateLimit .mail) + 9 ≤ 32 ∧
    guardCost .mail (candidateLimit .mail + 1) + 9 > 32 := by decide

/-- A candidate's observed version belongs to the same guard batch as the
authorization and deployment checks. It may represent observed absence. -/
theorem stale_page {db : Apply.DB} {stamp : Nat} {budget : Apply.Budget}
    {observations wrapper : List Apply.Op} {row : Apply.Op}
    (included : row ∈ observations) (stale : db row.key ≠ row.expected) :
    Apply.commit db stamp budget (wrapper ++ observations) = none :=
  Apply.stale_rejects (List.mem_append_right _ included) stale

/-- Filter after choosing the guarded prefix. A page may contain no matches
even though unvisited candidates remain. This law is for a fixed input list. -/
theorem filtered_partition {α : Type} (keep : α → Bool) (rows : List α) (n : Nat) :
    (rows.take n).filter keep ++ (rows.drop n).filter keep = rows.filter keep := by
  rw [← List.filter_append, List.take_append_drop]

inductive Status where
  | pending | active | suspended | deleted
  deriving DecidableEq

structure Account where
  id : Nat
  status : Status
  admin : Bool
  epoch : Nat

def liveAdmin (a : Account) : Bool := a.admin && decide (a.status = .active)

def enrolledAdmin (a : Account) : Bool :=
  a.admin && decide (a.status = .active ∨ a.status = .suspended)

def initialState (rows : List Account) : Nat × Bool :=
  (rows.countP liveAdmin, rows.any enrolledAdmin)

/-- When role changes are fenced, splitting the initial census cannot change
the active count or reopen bootstrap merely because an admin is suspended. -/
theorem census_append (xs ys : List Account) :
    initialState (xs ++ ys) =
      ((initialState xs).1 + (initialState ys).1, (initialState xs).2 || (initialState ys).2) := by
  simp [initialState]

theorem enrolled_blocks_bootstrap {rows : List Account} {a : Account}
    (member : a ∈ rows) (admin : a.admin = true)
    (state : a.status = .active ∨ a.status = .suspended) :
    (initialState rows).2 = true := by
  apply List.any_eq_true.mpr
  exact ⟨a, member, by simp [enrolledAdmin, admin, state]⟩

structure StoredSession where
  digest : Nat
  account : Nat
  history : Nat
  epoch : Nat
  browser : Session.Browser

/-- Discovery does not touch lastActivity or rely on the cleanup index. -/
def visible (now history owner key : Nat) (a : Account) (s : StoredSession) : Bool :=
  decide (key = s.digest ∧ owner = a.id ∧ a.id = s.account ∧ a.status = .active ∧
    history = s.history ∧ a.epoch = s.epoch) && Session.fresh now s.browser none

theorem session_authority {now history owner key : Nat} {a : Account} {s : StoredSession}
    (ok : visible now history owner key a s = true) :
    key = s.digest ∧ owner = a.id ∧ a.id = s.account ∧ a.status = .active ∧
    history = s.history ∧ a.epoch = s.epoch ∧
    now < s.browser.lastActivity + s.browser.limits.idle ∧
    now < s.browser.authTime + s.browser.limits.lifetime := by
  simp [visible, Session.fresh] at ok
  exact ⟨ok.1.1, ok.1.2.1, ok.1.2.2.1, ok.1.2.2.2.1, ok.1.2.2.2.2.1,
    ok.1.2.2.2.2.2, ok.2.2.2⟩

/-- D4. The publication states are authenticated application evidence. A
pending record can include an uncertain Publish. The accepted constructor
requires an already validated opaque Whistle publication ID. -/
inductive Publication where
  | pending | lookupOnly | quarantined | accepted (id : Nat)
  deriving DecidableEq

def publicationID : Publication → Option Nat
  | .accepted id => some id
  | _ => none

inductive MailTopic where
  | auth | notification
  deriving DecidableEq

structure Mail where
  history : Nat
  jobHistory : Nat
  deadline : Nat
  purpose : Nat
  topic : MailTopic
  publication : Publication
  privateContents : Nat

structure MailRow where
  purpose : Nat
  topic : MailTopic
  deadline : Nat
  publication : Publication
  deriving DecidableEq

/-- Eligibility is the result of checking the current account and, when
applicable, the link in the guarded read. No broker action is represented. -/
def inspectMail (authorized eligible : Bool) (now history : Nat) (m : Mail) : Option MailRow :=
  if authorized && eligible && decide (m.history = history ∧ m.jobHistory = history ∧ now < m.deadline)
  then some ⟨m.purpose, m.topic, m.deadline, m.publication⟩ else none

theorem mail_visibility {authorized eligible : Bool} {now history : Nat} {m : Mail} {row : MailRow} :
    inspectMail authorized eligible now history m = some row ↔
    authorized = true ∧ eligible = true ∧ m.history = history ∧ m.jobHistory = history ∧
    now < m.deadline ∧ row = ⟨m.purpose, m.topic, m.deadline, m.publication⟩ := by
  simp [inspectMail, and_assoc, eq_comm (a := row)]

theorem publication_evidence {authorized eligible : Bool} {now history id : Nat}
    {m : Mail} {row : MailRow} (shown : inspectMail authorized eligible now history m = some row) :
    publicationID row.publication = some id ↔ m.publication = .accepted id := by
  obtain ⟨_, _, _, _, _, rfl⟩ := mail_visibility.mp shown
  cases m.publication <;> simp [publicationID]

/-- At equal eligibility and public metadata the output is independent of
recipients, link tokens, contents and transport details. -/
theorem mail_redaction (authorized eligible : Bool) (now history replacement : Nat) (m : Mail) :
    inspectMail authorized eligible now history { m with privateContents := replacement } =
      inspectMail authorized eligible now history m := by rfl

theorem mail_examples :
    let m : Mail := ⟨1, 1, 10, 2, .auth, .pending, 23⟩
    inspectMail true true 9 1 m = some ⟨2, .auth, 10, .pending⟩ ∧
    inspectMail true true 9 1 {m with publication := .accepted 5} = some ⟨2, .auth, 10, .accepted 5⟩ ∧
    inspectMail true true 10 1 m = none ∧ inspectMail true false 9 1 m = none ∧
    inspectMail false true 9 1 m = none ∧ inspectMail true true 9 2 m = none := by decide

end Flint.AdminStorage
