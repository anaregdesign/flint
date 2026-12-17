import Flint.Administration

/-!
Each request represents a transactionally guarded read of a live browser session,
the current account and the observed proof. Session IDs denote opaque references.
The adapter checks deadlines, bounded epochs, WebAuthn and credential metadata.
A successful change consumes the proof and records its effects in one commit.
-/
namespace Flint.SelfService

open Administration

def live (r : Request) : Bool :=
  r.originOK && r.sessionLive && Account.accepts r.user r.sessionOwner r.sessionEpoch

def verify (r : Request) (p : Option Proof) : Bool :=
  live r && p.any fun e =>
    decide (e.reauth ∧ e.actor = r.user.id ∧ e.session = r.session ∧
      e.revision = r.revision ∧ e.history = r.history ∧ r.now < e.expiry)

variable {r : Request} {p : Option Proof} {a b : Account.State}

theorem proof_binding (ok : verify r p) :
    live r ∧ ∃ e, p = some e ∧ e.reauth ∧ e.actor = r.user.id ∧
    e.session = r.session ∧ e.revision = r.revision ∧ e.history = r.history ∧ r.now < e.expiry := by
  cases p <;> simp_all [verify]

structure Row where
  account : Nat
  history : Nat
  epoch : Nat
  authenticated : Nat
  activity : Nat
  expires : Nat

abbrev Sessions := Nat → Option Row

def eligible (r : Request) (s : Row) : Bool :=
  live r && Account.accepts r.user s.account s.epoch &&
    decide (r.history = s.history ∧ s.authenticated ≤ s.activity ∧
      s.activity ≤ r.now ∧ r.now < s.expires)

def page (r : Request) (rows : Sessions) (candidates : List Nat) : List Nat :=
  (candidates.take 20).filter fun id => (rows id).any (eligible r)

theorem bounded_page (r : Request) (rows : Sessions) (ids : List Nat) :
    (page r rows ids).length ≤ 20 ∧
    ∀ id ∈ page r rows ids, ∃ row, rows id = some row ∧
      row.account = r.user.id ∧ row.epoch = r.user.epoch ∧
      row.history = r.history ∧ r.now < row.expires := by
  constructor
  · exact Nat.le_trans (List.length_filter_le _ _) (by simp; omega)
  intro id mem
  have ok := (List.mem_filter.mp mem).2
  cases h : rows id with
  | none => simp [h] at ok
  | some row =>
    simp [h, eligible, Account.accepts] at ok
    exact ⟨row, rfl, ok.1.2.2.1.symm, ok.1.2.2.2.symm, ok.2.1.symm, ok.2.2.2.2⟩

def revokeOne (r : Request) (p : Option Proof) (rows : Sessions) (id : Nat) : Option Sessions :=
  if verify r p ∧ id ≠ r.session ∧ (rows id).any (eligible r) then
    some (fun i => if i = id then none else rows i)
  else none

theorem revoke_exact {old next : Sessions} {id : Nat}
    (ok : revokeOne r p old id = some next) :
    verify r p ∧ id ≠ r.session ∧ (old id).any (eligible r) ∧
    next id = none ∧ ∀ i, i ≠ id → next i = old i := by
  unfold revokeOne at ok
  split at ok
  · rename_i checks
    cases ok
    simp [checks.1, checks.2.1, checks.2.2]
    intro i ne
    simp [ne]
  · contradiction

/-- Loss is distinct from routine cleanup. The other credential IDs stay intact. -/
def revoke (r : Request) (p : Option Proof) (lost : Option Nat) : Option Account.State :=
  let s := r.user
  let remaining := lost.elim s.keys (fun id => s.keys.filter (· != id))
  if verify r p ∧ (∀ id, lost = some id → id ∈ s.keys) ∧ remaining ≠ [] then
    some { s with keys := remaining, epoch := s.epoch + 1 }
  else none

theorem revoke_all (ok : revoke r p none = some b) :
    verify r p ∧ b.id = r.user.id ∧ b.admin = r.user.admin ∧
    b.keys = r.user.keys ∧ b.epoch = r.user.epoch + 1 := by
  simp [revoke] at ok
  obtain ⟨⟨proof, _⟩, rfl⟩ := ok
  simp [proof]

theorem loss_exact {id : Nat} (ok : revoke r p (some id) = some b) :
    verify r p ∧ id ∈ r.user.keys ∧ b.keys ≠ [] ∧ id ∉ b.keys ∧
    (∀ i, i ≠ id → (i ∈ b.keys ↔ i ∈ r.user.keys)) ∧
    b.id = r.user.id ∧ b.admin = r.user.admin ∧ b.recoveryLocked = r.user.recoveryLocked ∧
    b.epoch = r.user.epoch + 1 := by
  simp [revoke] at ok
  obtain ⟨⟨proof, held, remaining⟩, rfl⟩ := ok
  simp [proof, held, remaining]
  exact fun _ ne _ => ne

theorem all_prior_revoked {lost : Option Nat} {events : List Account.Event}
    (ok : revoke r p lost = some a) (tail : Account.run a events = some b) :
    Account.accepts b r.user.id r.user.epoch = false := by
  apply Account.revoked_stays_revoked _ tail
  cases lost with
  | none => rw [(revoke_all ok).2.2.2.2]; exact Nat.lt_succ_self _
  | some _ => rw [(loss_exact ok).2.2.2.2.2.2.2.2]; exact Nat.lt_succ_self _

def protect (r : Request) (p : Option Proof) (lock : Bool) : Option Account.State :=
  if verify r p ∧ r.user.admin = false ∧ r.user.recoveryLocked ≠ lock ∧
      (lock = true → 2 ≤ r.user.keys.length) then
    some { r.user with recoveryLocked := lock }
  else none

theorem protection_policy {lock : Bool} (ok : protect r p lock = some b) :
    verify r p ∧ r.user.admin = false ∧ r.user.recoveryLocked ≠ lock ∧
    (lock = true → 2 ≤ r.user.keys.length) ∧ { r.user with recoveryLocked := lock } = b := by
  simpa [protect, and_assoc] using ok

theorem locked_recovery (locked : a.recoveryLocked = true) (ordinary : a.admin = false)
    (proof : Account.RecoveryProof) :
    Account.canRecover a proof = true ↔
    a.status = .active ∧ proof = .independentProtected := by
  simp [Account.recovery_policy, locked, ordinary]

theorem demotion_keeps_lock (ok : setRole r p a false = some b) :
    b.recoveryLocked = true ∧ b.admin = false ∧
    ∀ email, Account.canRecover b (.mail email) = false := by
  obtain ⟨_, _, change⟩ := Option.bind_eq_some_iff.mp ok
  split at change
  · cases change
    simp [Account.canRecover]
  · contradiction

open Apply

/-- Projection of a passkey change onto guarded key ownership, consumed proof,
notification, audit and receipt. The account document includes all current keys. -/
def keyChange (owner version proofId proofVersion operation : Nat) : List Op :=
  [⟨.account owner, some version, .put⟩,
   ⟨.grant proofId, some proofVersion, .delete⟩,
   ⟨.notification operation, none, .put⟩,
   ⟨.audit operation, none, .put⟩,
   ⟨.receipt operation, none, .put⟩]

theorem key_change_atomic {old next : DB} {stamp owner version proofId proofVersion operation : Nat}
    {budget : Budget}
    (ok : commit old stamp budget (keyChange owner version proofId proofVersion operation) = some next) :
    old (.account owner) = some version ∧ old (.grant proofId) = some proofVersion ∧
    next (.account owner) = some stamp ∧ next (.grant proofId) = none ∧
    next (.notification operation) = some stamp ∧ next (.audit operation) = some stamp ∧
    next (.receipt operation) = some stamp := by
  have guarded := (committed ok).2.2.2.2.1
  refine ⟨guarded ⟨.account owner, some version, .put⟩ (by simp [keyChange]),
    guarded ⟨.grant proofId, some proofVersion, .delete⟩ (by simp [keyChange]), ?_⟩
  rw [(committed ok).2.2.2.2.2]
  simp [keyChange, changes]

theorem reused_proof_rejected {old next : DB} {stamp owner version proofId proofVersion operation : Nat}
    {budget : Budget}
    (ok : commit old stamp budget (keyChange owner version proofId proofVersion operation) = some next)
    (later version' operation' : Nat) (cost : Budget) :
    commit next later cost (keyChange owner version' proofId proofVersion operation') = none := by
  apply stale_rejects (op := ⟨.grant proofId, some proofVersion, .delete⟩) (by simp [keyChange])
  simp [(key_change_atomic ok).2.2.2.1]

end Flint.SelfService
