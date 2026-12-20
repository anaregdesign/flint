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

/-- One owner read per dashboard session. A filtered session list reads one owner. -/
def candidateLimit : View → Nat
  | .dashboard => 10
  | _ => 20

def guardCost : View → Nat → Nat
  | .dashboard, n => n + n
  | .sessions, n => n + 1
  | _, n => n

theorem guard_budget {view : View} {n wrapper : Nat}
    (bounded : n ≤ candidateLimit view) (overhead : wrapper ≤ 9) :
    guardCost view n + wrapper ≤ 32 := by
  cases view <;> simp [candidateLimit, guardCost] at * <;> omega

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

structure Mail where
  history : Nat
  lastAttemptFailed : Bool
  lease : Option Nat
  submitted : Bool
  nextAttempt : Nat
  deadline : Nat

/-- The worker reports failure only while it owns this exact delivery lease. -/
def reportFailure (lease : Nat) (m : Mail) : Option Mail :=
  if m.lease = some lease then some {m with lastAttemptFailed := true, lease := none, submitted := false}
  else none

theorem superseded_failure {m : Mail} {lease : Nat} (superseded : m.lease ≠ some lease) :
    reportFailure lease m = none := by
  simp [reportFailure, superseded]

/-- The caller validates the account and any purpose-bound link in the same
transaction. Rescheduling leaves all message data and the original deadline intact. -/
def retry (now history : Nat) (eligible : Bool) (m : Mail) : Option Mail :=
  if eligible && m.lastAttemptFailed &&
      decide (m.lease = none ∧ m.history = history ∧ now < m.deadline ∧ (m.submitted = false ∨ now < m.nextAttempt)) then
    some {m with nextAttempt := now, lastAttemptFailed := false, submitted := false}
  else none

theorem retry_once {now history : Nat} {eligible : Bool} {m out : Mail}
    (ok : retry now history eligible m = some out) :
    eligible = true ∧ m.lastAttemptFailed = true ∧ m.lease = none ∧
    m.history = history ∧ now < m.deadline ∧ out.deadline = m.deadline ∧
    out.nextAttempt = now ∧ (∀ t, retry t history true out = none) := by
  simp [retry] at ok
  obtain ⟨⟨⟨auth, failed⟩, free, same, live, _⟩, rfl⟩ := ok
  simp [auth, failed, free, same, live, retry]

/-- After release a transport may have entered the DLQ. The issuer cannot
infer its absence from a failed SMTP status or a missing publication ID. -/
theorem retry_transport_fence {now history : Nat} {eligible : Bool} {m : Mail}
    (sent : m.submitted = true) (release : m.nextAttempt ≤ now) :
    retry now history eligible m = none := by
  simp [retry, sent, Nat.not_lt.mpr release]

end Flint.AdminStorage
