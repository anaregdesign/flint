import Flint.ClientAdmin
import Flint.SelfService

/-!
Project a browser write onto the account, single-use proof, registration policy,
audit and receipt. The adapter supplies the encrypted policy version as the
client guard, including on creation, and guards deployment and session as well.
The projection uses one current issuer and positive, distinct version stamps.
-/
namespace Flint.Developer

open ClientAdmin
open Apply

structure Write where
  account : Nat
  accountVersion : Nat
  proof : Nat
  proofVersion : Nat
  policyVersion : Nat
  operation : Nat

def ops (w : Write) : List Op := [
  ⟨.account w.account, some w.accountVersion, .check⟩,
  ⟨.grant w.proof, some w.proofVersion, .delete⟩,
  ⟨.client 0, some w.policyVersion, .put⟩,
  ⟨.audit w.operation, none, .put⟩,
  ⟨.receipt w.operation, none, .put⟩]

variable {db next : DB} {w : Write} {stamp : Nat} {b : Apply.Budget}

theorem atomic_write (ok : commit db stamp b (ops w) = some next) :
    db (.account w.account) = some w.accountVersion ∧
    db (.client 0) = some w.policyVersion ∧ db (.grant w.proof) = some w.proofVersion ∧
    next (.grant w.proof) = none ∧ next (.client 0) = some stamp ∧
    next (.audit w.operation) = some stamp ∧ next (.receipt w.operation) = some stamp := by
  obtain ⟨_, _, _, _, checks, rfl⟩ := committed ok
  simp [ops, changes] at checks ⊢
  grind

theorem spent_proof (ok : commit db stamp b (ops w) = some next)
    (other : Write) (same : other.proof = w.proof) (t : Nat) (budget : Apply.Budget) :
    commit next t budget (ops other) = none := by
  apply Option.eq_none_iff_forall_not_mem.mpr
  intro later again
  have spent := (atomic_write ok).2.2.2.1
  have reused := (atomic_write again).2.2.1
  simp [same, spent] at reused

theorem stale_account (changed : db (.account w.account) ≠ some w.accountVersion) :
    commit db stamp b (ops w) = none := by
  apply Option.eq_none_iff_forall_not_mem.mpr
  exact fun _ ok => changed (atomic_write ok).1

/-- A quota decision and a concurrent registration use the same policy
version. Even a fresh proof cannot overwrite the first winner. -/
theorem competing_registration (ok : commit db stamp b (ops w) = some next)
    (other : Write) (same : other.policyVersion = w.policyVersion)
    (fresh : w.policyVersion < stamp) (t : Nat) (budget : Apply.Budget) :
    commit next t budget (ops other) = none := by
  apply Option.eq_none_iff_forall_not_mem.mpr
  intro later again
  have advanced := (atomic_write ok).2.2.2.2.1
  have observed := (atomic_write again).2.1
  simp [same, advanced, Nat.ne_of_gt fresh] at observed

/-- Resolve the owner exclusively from the authenticated, passkey-bound request. -/
def issue (r : Administration.Request) (p : Option Administration.Proof)
    (existing : Option Client) (uri : String) (validated : Bool)
    (budget : ClientAdmin.Budget) (confirmed : Bool) : Bool :=
  deliver confirmed (create (.account r.user.id) (SelfService.verify r p) existing
    (.self uri validated) budget)

theorem issue_guard {r p existing uri validated budget confirmed}
    (ok : issue r p existing uri validated budget confirmed) :
    confirmed ∧ existing = none ∧ validated ∧ SelfService.live r ∧
      ∃ e, p = some e ∧ e.reauth ∧ e.actor = r.user.id ∧ e.session = r.session ∧
        e.revision = r.revision ∧ e.history = r.history ∧ r.now < e.expiry := by
  obtain ⟨done, row, staged⟩ := confirmed_only.mp ok
  obtain ⟨auth, absent, ⟨_, matchURI⟩, _⟩ := self_admission staged
  cases matchURI
  exact ⟨done, absent, rfl, SelfService.proof_binding auth⟩

/-- Suspension or deletion closes enabled clients under the guarded policy
write. The account guard prevents a racing registration from escaping it. -/
theorem closes_owned {owner : Nat} {c later : Client}
    (own : c.owner = .account owner) (on : c.enabled)
    (h : History (deactivate owner c) later) :
    (deactivate owner c).enabled = false ∧ later.epoch > c.epoch ∧ later.version > c.version := by
  have le := monotone_history h
  simp [deactivate, own, on] at le ⊢
  omega

end Flint.Developer
