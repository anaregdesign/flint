import Flint.Exchange
import Flint.Allocation
import Flint.Session

namespace Flint.Flow
open Exchange

/-- The server resolves opaque session and token handles to these bindings.
Issuer, browser/client ownership and grant provenance are checked by the caller. -/
structure Binding where
  history : Nat
  id : Nat
  epoch : Nat

def current (history : Nat) (a : Account.State) (b : Binding) : Bool :=
  history == b.history && Account.accepts a b.id b.epoch

def browser (history : Nat) (a : Account.State) (b : Binding) (s : Session.Browser) :=
  if current history a b then some s else none

/-- Called with a verified, unrevoked token record and enabled client. Lookup
uses the same immutable sector that the ID token used at issuance. -/
def userInfo (ledger : Identity.Ledger) (issuer sector : String) (a : Account.State)
    (history now expiry : Nat) (b : Binding) : Option String :=
  if current history a b && now < expiry then ledger.byKey issuer b.id sector else none

theorem userInfo_consistent {l l' : Identity.Ledger} {issuer sector idSub sub : String}
    {a : Account.State} {history now expiry : Nat} {b : Binding}
    (issued : l.byKey issuer b.id sector = some idSub) (later : Identity.History l l')
    (reply : userInfo l' issuer sector a history now expiry b = some sub) :
    sub = idSub ∧ now < expiry ∧ Account.accepts a b.id b.epoch = true := by
  simp [userInfo, current, Identity.history_stable later issued] at reply
  grind

theorem blocked (l : Identity.Ledger) (issuer sector : String) (a : Account.State)
    (history now expiry : Nat) (b : Binding) (s : Session.Browser)
    (h : history ≠ b.history ∨ Account.accepts a b.id b.epoch = false) :
    browser history a b s = none ∧ userInfo l issuer sector a history now expiry b = none := by
  rcases h with h | h <;> simp [browser, userInfo, current, h]

/-- A previously authenticated browser cannot reuse SSO after a suspension,
even after reinstatement and arbitrary further successful account operations. -/
theorem revoked_sso {a suspended later : Account.State} {events : List Account.Event}
    (stop : Account.step a .suspend = some suspended)
    (tail : Account.run suspended events = some later)
    (history now t : Nat) (s : Session.Browser)
    (p : Session.Policy) (r : Session.Request) :
    Session.evaluate now p r
      (browser history later ⟨history, a.id, a.epoch⟩ s) ≠ .reuse t := by
  intro ok
  obtain ⟨_, _, _, _, _, _, _, _, present, _⟩ := Session.reuse_policy ok
  simp [browser, current, Account.suspension_revokes stop tail] at present

/- A positive trace rules out a trivially rejecting machine. The environment
has issued a code and later a replacement enrollment grant. They are sampled
at different times. Account and client checks leave their timestamps unchanged. -/
namespace Scenarios

def start : Apply.DB
  | .account 7 => some 10
  | .client 2 => some 5
  | .grant 40 => some 15
  | .grant 41 => some 18
  | _ => none

def code : Code := ⟨40, 15, 1, 200, 2, 5, "https://blog.example/cb", 42, 7, 0, ⟨1, 1⟩, ["email"], true⟩
def req : AttemptContext :=
  ⟨1, 100, some (.code 40 2 "https://blog.example/cb" 42), 23, 30, ⟨2048, 8192, 24, 512⟩⟩
def active : Account.State := ⟨7, 3, false, .active, [77], 0, false⟩
def evidence : Evidence := ⟨active, 10, true, 88, Connection.initial, none⟩
def mail : Recovery := ⟨41, 18, 1, 240, 7, 10, 3⟩
def confirm : AttemptContext :=
  { req with action := some (.recover 41 3), now := 180, operation := 24, stamp := 31 }

theorem registration_to_recovery :
    (do
      let a ← Account.step (Account.signup 7 3) (.activate (some 3) (some 77))
      guard (Account.canSignIn a 77)
      let (allocated, l) ← Allocation.reserve "https://id.example" start Identity.empty
        ⟨a.id, 10, 2, 5, "group.example", "X7", 22⟩ 20 req.budget
      let db ← exchange allocated code req { evidence with account := a }
      let sub ← userInfo l "https://id.example" "group.example" a 1 120 300 ⟨1, 7, 0⟩
      let (after, a') ← recover db mail confirm a 10 78
      let old := userInfo l "https://id.example" "group.example" a' 1 190 300 ⟨1, 7, 0⟩
      return (db (.token 88), sub, old, Account.canSignIn a' 78,
        l.byKey "https://id.example" a'.id "group.example", after (.grant 41))) =
        some (some 30, "X7", none, true, some "X7", none) := by rfl

theorem replay_response :
    (do
      let db ← exchange start code req evidence
      let retry := { req with now := 130, stamp := 32, operation := 25 }
      let again := exchange db code retry { evidence with token := 89 }
      let origin := Spent.mk code 30 88
      let wrong := revoke db origin 30 { retry with action := some (.code 40 3 code.redirect 42) }
      let unrelated := revoke db origin 30 { retry with action := some (.code 99 2 code.redirect 42) }
      let after ← revoke db origin 30 retry
      return (again.isNone, wrong.isNone, unrelated.isNone, after (.token 88), after (.token 89))) =
      some (true, true, true, none, none) := by decide

theorem invalid_exchanges :
    let denied := fun r => (exchange start code r evidence).isNone
    denied { req with action := some (.code 99 2 code.redirect 42) } ∧
    denied { req with action := some (.code 40 3 code.redirect 42) } ∧
    denied { req with action := some (.code 40 2 (code.redirect ++ "/") 42) } ∧
    denied { req with action := some (.code 40 2 code.redirect 43) } ∧
    denied { req with now := 200 } ∧ denied { req with history := 2 } ∧
    denied { req with budget := ⟨1000, 1000, 129, 100⟩ } ∧
    (exchange start code req { evidence with accountVersion := 9 }).isNone ∧
    (exchange start code req { evidence with clientEnabled := false }).isNone ∧
    (recover start mail { confirm with action := none } active 10 78).isNone ∧
    (recover start mail { confirm with action := some (.confirm 41 3) } active 10 78).isNone ∧
    (recover start mail confirm active 11 78).isNone := by decide

theorem concurrent_recovery :
    (do
      let (db, _) ← recover start mail confirm active 10 78
      let replay := recover db mail { confirm with operation := 27 } active 10 79
      return (replay.isNone, (exchange db code req evidence).isNone)) =
      some (true, true) := by decide

theorem confirmation_once :
    let grant : Grant := ⟨41, 18, 1, 240, .confirm 41 3⟩
    let act := { confirm with action := some (.confirm 41 3) }
    (consume start grant { act with action := none } []).isNone ∧
    (do
      let db ← consume start grant act [⟨.grant 100, none, .put⟩]
      return (db (.grant 100), (consume db grant { act with operation := 29 } []).isNone)) =
      some (some 31, true) := by decide

end Scenarios
end Flint.Flow
