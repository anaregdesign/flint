import Flint.Account

/-!
The browser requests a discoverable assertion. The adapter supplies the
verified key and the account identified by this challenge's assertion.
Only the active epoch and ID are needed for the new session.
-/
namespace Flint.Login

structure Challenge where
  nonce : Nat
  allowCredentials : Option (List Nat)

def start (nonce : Nat) := Challenge.mk nonce none

theorem discoverable (nonce : Nat) : (start nonce).allowCredentials = none := rfl

abbrev Session := Nat × Nat

def finish (a : Account.State) (verified : Option Nat) : Option Session :=
  if Account.reauthenticated a verified then some (a.id, a.epoch) else none

theorem confirmed {a : Account.State} {verified : Option Nat} {session : Session}
    (ok : finish a verified = some session) :
    (∃ key, verified = some key ∧ a.status = .active ∧ key ∈ a.keys) ∧
    session = (a.id, a.epoch) := by
  unfold finish at ok
  split at ok
  · rename_i valid
    cases ok
    refine ⟨?_, rfl⟩
    cases verified <;> simp [Account.reauthenticated, Account.canSignIn] at valid ⊢
    exact valid
  · contradiction

theorem no_assertion (a : Account.State) : finish a none = none := by
  simp [finish, Account.reauthenticated]

theorem rejected_keeps_session (a : Account.State) (verified : Option Nat)
    (old : Option Session) (invalid : Account.reauthenticated a verified = false) :
    (finish a verified <|> old) = old := by
  simp [finish, invalid]

theorem account_selection (a : Account.State) (key : Nat) (old : Option Session)
    (live : Account.canSignIn a key) :
    (finish a (some key) <|> old) = some (a.id, a.epoch) := by
  simp [finish, Account.reauthenticated, live]

end Flint.Login
