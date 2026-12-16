import Flint.Account

/-!
Interactive login at one issuer. A label represents a canonical mailbox.
The adapter supplies either a verified assertion key for this challenge or
no evidence. Success describes a confirmed guarded commit. The browser keeps
an optional list per origin, separate from the authenticated session.
-/
namespace Flint.Login

structure Challenge where
  nonce : Nat
  expected : Option Nat

def start (digest : Nat → Nat → Nat) (nonce : Nat) (email : Option Nat) : Challenge :=
  ⟨nonce, email.map (digest nonce)⟩

def options (c : Challenge) : Nat × Option (List Nat) := (c.nonce, none)

theorem discoverable (digest : Nat → Nat → Nat) (nonce : Nat) (x y : Option Nat) :
    options (start digest nonce x) = options (start digest nonce y) ∧
    (options (start digest nonce x)).2 = none := ⟨rfl, rfl⟩

structure Receipt where
  account : Nat
  epoch : Nat
  email : Nat
  deriving DecidableEq

def finish (digest : Nat → Nat → Nat) (c : Challenge) (a : Account.State)
    (verified : Option Nat) : Option Receipt :=
  if Account.reauthenticated a verified ∧
      (c.expected = none ∨ c.expected = some (digest c.nonce a.email)) then
    some ⟨a.id, a.epoch, a.email⟩
  else none

def session (old : Option (Nat × Nat)) (result : Option Receipt) :=
  match result with
  | none => old
  | some r => some (r.account, r.epoch)

variable {digest : Nat → Nat → Nat} {nonce : Nat} {a : Account.State} {verified email : Option Nat}
  {r : Receipt}

theorem confirmed (faithful : ∀ x y, digest nonce x = digest nonce y → x = y)
    (ok : finish digest (start digest nonce email) a verified = some r) :
    (∃ key, verified = some key ∧ a.status = .active ∧ key ∈ a.keys) ∧
    (email = none ∨ email = some a.email) ∧ r = ⟨a.id, a.epoch, a.email⟩ := by
  unfold finish at ok
  split at ok
  · rename_i valid
    obtain ⟨proof, bound⟩ := valid
    cases ok
    refine ⟨?_, ?_, rfl⟩
    · cases verified <;> simp [Account.reauthenticated, Account.canSignIn] at proof ⊢
      exact proof
    · cases email with
      | none => exact Or.inl rfl
      | some x =>
        simp [start] at bound
        exact Or.inr (congrArg some (faithful _ _ bound))
  · contradiction

theorem mismatch (faithful : ∀ x y, digest nonce x = digest nonce y → x = y)
    {x : Nat} (changed : x ≠ a.email) (old : Option (Nat × Nat)) :
    let result := finish digest (start digest nonce (some x)) a verified
    result = none ∧ session old result = old := by
  have different : digest nonce x ≠ digest nonce a.email := fun eq => changed (faithful _ _ eq)
  simp [finish, start, different, session]

theorem no_assertion (digest : Nat → Nat → Nat) (c : Challenge) (a : Account.State) :
    finish digest c a none = none := by
  simp [finish, Account.reauthenticated]

theorem matching_or_blank (digest : Nat → Nat → Nat) (nonce key : Nat) (a : Account.State)
    (live : Account.canSignIn a key) :
    let result := some (Receipt.mk a.id a.epoch a.email)
    finish digest (start digest nonce none) a (some key) = result ∧
    finish digest (start digest nonce (some a.email)) a (some key) = result := by
  simp [finish, start, Account.reauthenticated, live]

def forget (x : Nat) (saved : List Nat) := saved.filter (· != x)

def remember (optIn : Bool) (result : Option Receipt) (saved : List Nat) : List Nat :=
  match optIn, result with
  | true, some receipt => receipt.email :: (forget receipt.email saved).take 4
  | _, _ => saved

theorem remembered (optIn : Bool) (result : Option Receipt) (saved : List Nat)
    (changed : remember optIn result saved ≠ saved) :
    optIn = true ∧ ∃ receipt, result = some receipt ∧
      (remember optIn result saved).head? = some receipt.email ∧
      (remember optIn result saved).length ≤ 5 := by
  cases optIn <;> cases result <;> simp [remember] at changed ⊢
  omega

theorem forgotten (x y : Nat) (saved : List Nat) :
    y ∈ forget x saved ↔ y ∈ saved ∧ y ≠ x := by
  simp [forget]

end Flint.Login
