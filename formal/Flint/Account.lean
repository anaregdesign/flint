import Std

/-!
One account in one issuer. Email addresses and credential IDs are abstract labels.
An event carries evidence already validated for this account, purpose and version.
In particular, email grants must be consumed atomically, WebAuthn enrollment must
reserve a fresh credential ID, and operator events require operator authorization.
These events preserve the role between guarded role changes in Administration.
Trusted provisioning chooses the initial admin flag. Public signup uses the default.
Neither untrusted requests nor delivery of email constitute these events.
-/

namespace Flint.Account

inductive Status where
  | pending | active | suspended | deleted
  deriving DecidableEq

structure State where
  id : Nat
  email : Nat
  admin : Bool
  status : Status
  keys : List Nat
  epoch : Nat
  recoveryLocked : Bool
  deriving DecidableEq

def signup (id email : Nat) (admin : Bool := false) : State :=
  ⟨id, email, admin, .pending, [], 0, false⟩

/-- Account-side check for a session or UserInfo token. Expiry is checked separately. -/
def accepts (s : State) (id epoch : Nat) : Bool :=
  decide (s.status = .active ∧ s.id = id ∧ s.epoch = epoch)

/-- The input names the credential in a verified WebAuthn assertion. -/
def canSignIn (s : State) (key : Nat) : Bool :=
  decide (s.status = .active ∧ key ∈ s.keys)

def reauthenticated (s : State) (proof : Option Nat) : Bool :=
  proof.any (canSignIn s)

inductive RecoveryProof where
  | mail (verifiedEmail : Nat)
  | independentAdmin
  | independentProtected

def canRecover (s : State) (proof : RecoveryProof) : Bool :=
  decide (s.status = .active) &&
    match proof with
    | .mail email => !s.admin && !s.recoveryLocked && email == s.email
    | .independentAdmin => s.admin
    | .independentProtected => !s.admin && s.recoveryLocked

inductive Event where
  | activate (confirmed firstKey : Option Nat)
  | add (proof : Option Nat) (newKey : Nat)
  | remove (proof : Option Nat) (oldKey : Nat)
  | changeEmail (proof verifiedNewEmail : Option Nat)
  | recover (proof : RecoveryProof) (replacement : Option Nat)
  | suspend | reinstate | delete

private def commit (ok : Bool) (next : State) : Option State :=
  if ok then some next else none

/-- A successful step is one committed account change. A rejected event makes no write. -/
def step (s : State) : Event → Option State
  | .activate confirmed first => first.bind fun key =>
    commit (decide (s.status = .pending) && confirmed == some s.email)
      { s with status := .active, keys := [key] }
  | .add proof key =>
    commit (reauthenticated s proof && !s.keys.contains key)
      { s with keys := key :: s.keys }
  | .remove proof key =>
    let remaining := s.keys.erase key
    commit (reauthenticated s proof && s.keys.contains key && !remaining.isEmpty)
      { s with keys := remaining }
  | .changeEmail proof verified => verified.bind fun email =>
    commit (reauthenticated s proof && email != s.email) { s with email }
  | .recover proof replacement => replacement.bind fun key =>
    commit (canRecover s proof && !s.keys.contains key)
      { s with keys := [key], epoch := s.epoch + 1 }
  | .suspend =>
    commit (decide (s.status = .active)) { s with status := .suspended, epoch := s.epoch + 1 }
  | .reinstate =>
    commit (decide (s.status = .suspended)) { s with status := .active }
  | .delete =>
    commit (decide (s.status ≠ .deleted)) { s with status := .deleted, keys := [], epoch := s.epoch + 1 }

private theorem commit_iff {ok : Bool} {s t : State} :
    commit ok s = some t ↔ ok = true ∧ s = t := by
  cases ok <;> simp [commit]

variable {s t u : State} {e : Event}

def HasKey (s : State) : Prop :=
  s.status = .active ∨ s.status = .suspended → s.keys ≠ []

private theorem step_preserves (h : step s e = some t) :
    t.id = s.id ∧ t.admin = s.admin ∧ s.epoch ≤ t.epoch ∧ (HasKey s → HasKey t) := by
  cases e <;> simp only [step, Option.bind_eq_some_iff, commit_iff] at h
  all_goals
    first | obtain ⟨ok, rfl⟩ := h | obtain ⟨_, _, ok, rfl⟩ := h
    simp_all [HasKey]

theorem step_id (h : step s e = some t) : t.id = s.id :=
  (step_preserves h).1

/-- A trace projects the issuer's permanent reservations onto credential IDs.
The caller supplies reservations from before the trace, including other accounts.
Only a key still on this account can remain enrolled without a new reservation. -/
def runWithReservations (s : State) (reserved : List Nat) : List Event → Option State
  | [] => some s
  | e :: es => (step s e).bind fun next =>
    if ∀ key ∈ next.keys, key ∈ s.keys ∨ key ∉ reserved then
      runWithReservations next (s.keys ++ reserved) es
    else none

def run (s : State) (events : List Event) : Option State :=
  runWithReservations s [] events

variable {es : List Event}

theorem run_invariants {reserved : List Nat}
    (h : runWithReservations s reserved es = some t) :
    t.id = s.id ∧ t.admin = s.admin ∧ s.epoch ≤ t.epoch ∧ (HasKey s → HasKey t) := by
  induction es generalizing s reserved with
  | nil =>
    cases Option.some.inj h
    simp
  | cons e rest ih =>
    obtain ⟨v, hv, tail⟩ := Option.bind_eq_some_iff.mp h
    split at tail
    · obtain ⟨vi, va, ve, vk⟩ := step_preserves hv
      obtain ⟨ti, ta, te, tk⟩ := ih tail
      exact ⟨ti.trans vi, ta.trans va, Nat.le_trans ve te, tk ∘ vk⟩
    · contradiction

theorem retired_key_unusable {reserved : List Nat} {key : Nat}
    (held : key ∈ reserved) (retired : key ∉ s.keys)
    (h : runWithReservations s reserved es = some t) :
    key ∉ t.keys ∧ canSignIn t key = false := by
  induction es generalizing s reserved with
  | nil =>
    cases Option.some.inj h
    simp [canSignIn, retired]
  | cons e rest ih =>
    obtain ⟨v, _, tail⟩ := Option.bind_eq_some_iff.mp h
    split at tail
    · rename_i fresh
      exact ih (List.mem_append_right _ held)
        (fun mem => (fresh key mem).elim retired (· held)) tail
    · contradiction

theorem activation_requires_both {confirmed first : Option Nat}
    (h : step s (.activate confirmed first) = some t) :
    s.status = .pending ∧ confirmed = some s.email ∧
    ∃ key, first = some key ∧ canSignIn t key = true := by
  simp [step, Option.bind_eq_some_iff, commit_iff] at h
  obtain ⟨key, hk, ⟨hp, he⟩, rfl⟩ := h
  exact ⟨hp, he, key, hk, by simp [canSignIn]⟩

theorem deletion_revokes (h : step s .delete = some t) :
    t.status = .deleted ∧ t.keys = [] ∧ accepts t s.id s.epoch = false := by
  simp only [step, commit_iff] at h
  obtain ⟨_, rfl⟩ := h
  simp [accepts]

/-- No other event can bypass activation by taking a pending account live. -/
theorem pending_gate (pending : s.status = .pending) (h : step s e = some t)
    (live : t.status ≠ .deleted) :
    ∃ key, e = .activate (some s.email) (some key) ∧ canSignIn t key = true := by
  have blocked (proof : Option Nat) : reauthenticated s proof = false := by
    cases proof <;> simp [reauthenticated, canSignIn, pending]
  cases e with
  | activate confirmed first =>
    obtain ⟨_, rfl, key, rfl, signIn⟩ := activation_requires_both h
    exact ⟨key, rfl, signIn⟩
  | delete => exact (live (deletion_revokes h).1).elim
  | _ => simp [step, commit, canRecover, pending, blocked] at h

theorem edits_require_reauth {proof : Option Nat} (key : Nat) (address : Option Nat)
    (h : reauthenticated s proof = false) :
    step s (.add proof key) = none ∧ step s (.remove proof key) = none ∧
    step s (.changeEmail proof address) = none := by
  cases address <;> simp [step, h, commit]

theorem admin_rejects_mail (h : s.admin = true) (address : Nat) (replacement : Option Nat) :
    step s (.recover (.mail address) replacement) = none := by
  cases replacement <;> simp [step, h, commit, canRecover]

theorem suspended_cannot_recover (h : s.status = .suspended)
    (proof : RecoveryProof) (replacement : Option Nat) :
    step s (.recover proof replacement) = none := by
  cases replacement <;> simp [step, h, commit, canRecover]

theorem recovery_policy (s : State) (proof : RecoveryProof) :
    canRecover s proof = true ↔ s.status = .active ∧
      ((s.admin = false ∧ s.recoveryLocked = false ∧ proof = .mail s.email) ∨
       (s.admin = false ∧ s.recoveryLocked = true ∧ proof = .independentProtected) ∨
       (s.admin = true ∧ proof = .independentAdmin)) := by
  cases proof <;> simp [canRecover, and_assoc]

theorem replacement_keeps_lock {proof : RecoveryProof} {key : Nat}
    (ok : step s (.recover proof (some key)) = some t) :
    t.recoveryLocked = s.recoveryLocked := by
  simp only [step, Option.bind_some, commit_iff] at ok
  obtain ⟨_, rfl⟩ := ok
  rfl

theorem deleted_terminal (h : s.status = .deleted) (event : Event) : step s event = none := by
  have blocked (proof : Option Nat) : reauthenticated s proof = false := by
    cases proof <;> simp [reauthenticated, canSignIn, h]
  cases event <;> simp [step, commit, h, blocked, canRecover]

/-- Strict epoch advances cannot be undone by any number of later events. -/
theorem revoked_stays_revoked (advance : s.epoch < t.epoch) (tail : run t es = some u) :
    accepts u s.id s.epoch = false := by
  have lt := Nat.lt_of_lt_of_le advance (run_invariants tail).2.2.1
  simp [accepts, Nat.ne_of_gt lt]

theorem suspension_revokes (h : step s .suspend = some t) (tail : run t es = some u) :
    accepts u s.id s.epoch = false := by
  simp only [step, commit_iff] at h
  obtain ⟨_, rfl⟩ := h
  exact revoked_stays_revoked (Nat.lt_succ_self _) tail

theorem recovery_revokes {proof : RecoveryProof} {replacement : Option Nat}
    (h : step s (.recover proof replacement) = some t) (tail : run t es = some u) :
    accepts u s.id s.epoch = false ∧
    (∀ old ∈ s.keys, canSignIn t old = false) ∧
    (∃ key, replacement = some key ∧ canSignIn t key = true) := by
  simp [step, Option.bind_eq_some_iff, commit_iff, canRecover] at h
  obtain ⟨key, hk, ⟨⟨active, _⟩, fresh⟩, rfl⟩ := h
  refine ⟨revoked_stays_revoked (Nat.lt_succ_self _) tail, ?_,
    key, hk, by simp [canSignIn, active]⟩
  intro old enrolled
  have distinct : old ≠ key := by rintro rfl; contradiction
  simp [canSignIn, distinct]

/-- A recovery retires every previously enrolled key for the rest of the trace. -/
theorem recovery_keys_stay_retired {reserved : List Nat} {proof : RecoveryProof}
    {replacement : Option Nat}
    (h : runWithReservations s reserved (.recover proof replacement :: es) = some u) :
    ∀ old ∈ s.keys, old ∉ u.keys ∧ canSignIn u old = false := by
  obtain ⟨v, changed, tail⟩ := Option.bind_eq_some_iff.mp h
  split at tail
  · obtain ⟨_, revoked, _, _, live⟩ := recovery_revokes changed (es := []) rfl
    have active := (of_decide_eq_true live).1
    intro old enrolled
    have gone := revoked old enrolled
    simp [canSignIn, active] at gone
    exact retired_key_unusable (List.mem_append_left _ enrolled) gone tail
  · contradiction

/-- Witness that the email-recovery path is available for an ordinary account. -/
theorem signup_recovery (id email key replacement : Nat) (fresh : replacement ≠ key) :
    run (signup id email) [.activate (some email) (some key),
      .recover (.mail email) (some replacement)] =
      some ⟨id, email, false, .active, [replacement], 1, false⟩ := by
  simp [run, runWithReservations, signup, step, commit, canRecover, fresh]

theorem retired_examples :
    let a := signup 1 5
    let activate := Event.activate (some 5) (some 7)
    runWithReservations a [7] [activate] = none ∧
    run a [activate, .recover (.mail 5) (some 8), .add (some 8) 7] = none ∧
    run a [activate, .add (some 7) 8, .remove (some 8) 7,
      .recover (.mail 5) (some 7)] = none := by decide

theorem admin_lifecycle :
    run (signup 1 5 true) [.activate (some 5) (some 7), .add (some 7) 8,
      .remove (some 8) 7, .changeEmail (some 8) (some 6), .suspend, .reinstate,
      .recover .independentAdmin (some 9)] =
      some ⟨1, 6, true, .active, [9], 2, false⟩ := by decide

theorem rejected_examples :
    let a := signup 1 5
    let b := { a with status := .active, keys := [7] }
    step a (.activate none (some 7)) = none ∧
    step a (.activate (some 5) none) = none ∧
    step b (.remove (some 7) 7) = none ∧
    step b (.changeEmail (some 7) none) = none ∧
    step b (.recover (.mail 4) (some 8)) = none ∧
    step b (.recover (.mail 5) (some 7)) = none := by decide

end Flint.Account
