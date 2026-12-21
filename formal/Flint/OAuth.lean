import Flint.ClientAdmin

/-!
One issuer and one code-derived family. Generation numbers stand for the
positions of known opaque refresh handles in the lineage. Only a verified
lookup supplies a generation. The live registry resolves the audience and
checks common operator control. Access and rotation both use the same serialized snapshot.
-/
namespace Flint.OAuth

/-- A registration stores an exact API audience ID. A shared public subject
never confers API rights, even to two apps of the same account. -/
def target (configured actual : Nat) (source dest : ClientAdmin.Owner)
    (enabled confidential : Bool) : Bool :=
  match source with
  | .operator label =>
    decide (label ≠ "" ∧ configured = actual ∧ source = dest) && enabled && confidential
  | .account _ => false

theorem audience_control {configured actual : Nat} {source dest : ClientAdmin.Owner}
    {enabled confidential : Bool}
    (ok : target configured actual source dest enabled confidential) :
    configured = actual ∧ enabled ∧ confidential ∧
    ∃ label, label ≠ "" ∧ source = .operator label ∧ dest = .operator label := by
  cases source <;> simp [target] at ok ⊢ <;> grind

structure Grant where
  client : Nat
  session : Nat
  audience : Option Nat
  scopes : List String
  expiry : Nat
  deriving DecidableEq

structure Family where
  grant : Grant
  current : Nat
  deriving DecidableEq

structure View where
  now : Nat
  accountAndPolicyValid : Bool
  connection : Connection.State
  generation : Connection.Generation
  ended : Nat → Bool
  termsCurrent : Bool

def usable (v : View) (g : Grant) : Bool :=
  v.accountAndPolicyValid && !v.ended g.session && decide (v.now < g.expiry) &&
    Connection.active v.connection v.generation

/-- A deleted family is absent. Every descended access token still needs
its family, even when its own deadline has not yet passed. -/
def inspect (v : View) (state : Option Family) (caller : Nat)
    (confidential : Bool) (expires : Nat) : Option Grant := do
  let f ← state
  let g := f.grant
  if confidential ∧ caller = g.audience.getD g.client ∧ usable v g ∧ v.now < expires
    then some g else none

def protection (g : Grant) (issued approved firstParty locked : Bool) : Option Bool :=
  if g.audience.isNone && issued && approved && firstParty then some locked else none

structure Attempt where
  client : Nat
  handle : Nat
  audience : Option Nat
  scopes : List String

structure Outcome where
  after : Option Family
  issued : Bool
  deriving DecidableEq

def refresh (v : View) (state : Option Family) (r : Attempt) : Outcome :=
  match state with
  | none => ⟨none, false⟩
  | some f =>
    if r.client ≠ f.grant.client ∨ r.handle > f.current ∨ v.now ≥ f.grant.expiry then
      ⟨state, false⟩
    else if r.handle < f.current then ⟨none, false⟩
    else if usable v f.grant ∧ v.termsCurrent ∧ Connection.current v.connection v.generation ∧
        r.audience = f.grant.audience ∧ r.scopes = f.grant.scopes then
      ⟨some {f with current := f.current + 1}, true⟩
    else ⟨state, false⟩

variable {v : View} {f : Family} {r : Attempt} {s : Option Family}
  {g : Grant} {caller expiry : Nat} {confidential : Bool}

theorem only_audience (ok : inspect v s caller confidential expiry = some g) :
    confidential ∧ caller = g.audience.getD g.client ∧ v.now < g.expiry ∧ v.now < expiry ∧
    v.ended g.session = false ∧ Connection.active v.connection v.generation := by
  cases s <;> simp [inspect, usable] at ok
  grind

theorem recovery_check {issued approved firstParty locked answer : Bool}
    (ok : protection g issued approved firstParty locked = some answer) :
    g.audience = none ∧ issued ∧ approved ∧ firstParty ∧ answer = locked := by
  simp [protection] at ok
  grind

theorem rotation (ok : (refresh v (some f) r).issued) :
    r.client = f.grant.client ∧ r.handle = f.current ∧
    r.audience = f.grant.audience ∧ r.scopes = f.grant.scopes ∧
    usable v f.grant ∧ v.termsCurrent ∧ Connection.current v.connection v.generation ∧
    (refresh v (some f) r).after = some ⟨f.grant, f.current + 1⟩ := by
  simp only [refresh] at ok ⊢
  split at ok <;> grind

theorem replay_revokes (ok : (refresh v (some f) r).issued)
    {later : View} (beforeExpiry : later.now < f.grant.expiry) :
    refresh later (refresh v (some f) r).after r = ⟨none, false⟩ := by
  obtain ⟨client, current, _, _, _, _, _, after⟩ := rotation ok
  rw [after]
  simp [refresh, client, current, beforeExpiry]

theorem revoked_stays_dead :
    refresh v none r = ⟨none, false⟩ ∧ inspect v none caller confidential expiry = none := by
  simp [refresh, inspect]

theorem end_session (logout : v.ended f.grant.session) :
    (refresh v (some f) r).issued = false ∧
    inspect v (some f) caller confidential expiry = none := by
  simp [refresh, inspect, usable, logout]
  split <;> grind

/-- Projection of a successful rotation onto the shared family version
and the newly minted access and refresh handles. Additional guards and
effects are retained in the batch. -/
def batch (id version access handle : Nat) (others : List Apply.Op) : List Apply.Op :=
  ⟨.grant id, some version, .put⟩ :: ⟨.token access, none, .put⟩ ::
  ⟨.reservation handle, none, .put⟩ :: others

theorem atomic_rotation {db next : Apply.DB} {stamp id version access handle : Nat}
    {cost : Apply.Budget} {others : List Apply.Op}
    (ok : Apply.commit db stamp cost (batch id version access handle others) = some next) :
    db (.grant id) = some version ∧ next (.grant id) = some stamp ∧
    next (.token access) = some stamp ∧ next (.reservation handle) = some stamp ∧
    ∀ attempt budget token fresh ops,
      Apply.commit next attempt budget (batch id version token fresh ops) = none := by
  have mem : Apply.Op.mk (.grant id) (some version) .put ∈ batch id version access handle others :=
    by simp [batch]
  have updated : next (.grant id) = some stamp := Apply.effect ok mem
  refine ⟨(Apply.committed ok).2.2.2.2.1 _ mem, updated,
    Apply.effect (op := ⟨.token access, none, .put⟩) ok (by simp [batch]),
    Apply.effect (op := ⟨.reservation handle, none, .put⟩) ok (by simp [batch]), ?_⟩
  intro attempt budget token fresh ops
  apply Apply.stale_rejects (op := ⟨.grant id, some version, .put⟩) (by simp [batch])
  unfold Apply.commit at ok
  split at ok
  · rename_i accepted
    have check := List.all_eq_true.mp (Bool.and_eq_true _ _ |>.mp accepted).2 _ mem
    simp [Apply.guardOK] at check
    simp [updated, Nat.ne_of_gt check.2]
  · contradiction

theorem example_trace :
    let c := Connection.connect Connection.initial []
    let view : View := ⟨20, true, c, c.generation, fun _ => false, true⟩
    let grant : Grant := ⟨1, 10, some 2, ["openid", "api", "offline_access"], 50⟩
    let family := some (Family.mk grant 0)
    let attempt : Attempt := ⟨1, 0, some 2, grant.scopes⟩
    let rotated := refresh view family attempt
    rotated.issued ∧ inspect view rotated.after 2 true 30 = some grant ∧
    inspect view rotated.after 1 true 30 = none ∧
    inspect view (refresh view rotated.after attempt).after 2 true 30 = none := by decide

end Flint.OAuth
