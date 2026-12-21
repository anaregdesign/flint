import Flint.Apply
import Flint.Account
import Flint.Identity
import Flint.Connection

/-!
A linearization point in the shared Namespace, independent of replica.
The request contains authenticated client identity and S256(verifier), or
validated enrollment evidence. Raw network data cannot supply these facts.
All times are samples immediately before submission, in one clock domain.
-/
namespace Flint.Exchange
open Apply

/-- The first argument identifies the presented secret by its verified digest.
Other bindings alone can be identical for two separate authorizations. -/
inductive Purpose where
  | code (id client : Nat) (redirect : String) (challenge : Nat)
  | confirm (id email : Nat)
  | recoveryLink (id email : Nat)
  | recover (id email : Nat)
  deriving DecidableEq

def Purpose.id : Purpose → Nat
  | .code k .. | .confirm k _ | .recoveryLink k _ | .recover k _ => k

structure Grant where
  id : Nat
  version : Nat
  history : Nat
  expires : Nat
  binding : Purpose

structure AttemptContext where
  history : Nat
  now : Nat
  action : Option Purpose -- GET of an email link has no consuming action
  operation : Nat
  stamp : Nat
  budget : Budget

def batch (g : Grant) (r : AttemptContext) (effects : List Op) : List Op :=
  ⟨.grant g.id, some g.version, .delete⟩ ::
  ⟨.receipt r.operation, none, .put⟩ :: effects

def consume (db : DB) (g : Grant) (r : AttemptContext) (effects : List Op) : Option DB :=
  if r.history = g.history ∧ r.now < g.expires ∧ r.action = some g.binding ∧
      g.binding.id = g.id then
    commit db r.stamp r.budget (batch g r effects)
  else none

variable {db next : DB} {g : Grant} {r : AttemptContext} {ops : List Op}

theorem authorized (ok : consume db g r ops = some next) :
    r.history = g.history ∧ r.now < g.expires ∧ r.action = some g.binding ∧
    commit db r.stamp r.budget (batch g r ops) = some next := by
  unfold consume at ok
  split at ok <;> simp_all

theorem exact_grant (ok : consume db g r ops = some next) :
    r.action.map Purpose.id = some g.id := by
  unfold consume at ok
  split at ok <;> simp_all

theorem grant_and_receipt (ok : consume db g r ops = some next) :
    next (.grant g.id) = none ∧ next (.receipt r.operation) = some r.stamp := by
  have h := (authorized ok).2.2.2
  exact ⟨effect (op := ⟨.grant g.id, some g.version, .delete⟩) h (by simp [batch]),
         effect (op := ⟨.receipt r.operation, none, .put⟩) h (by simp [batch])⟩

theorem no_replay (ok : consume db g r ops = some next)
    (g' : Grant) (same : g'.id = g.id) (r' : AttemptContext) (other : List Op) :
    consume next g' r' other = none := by
  unfold consume
  split
  · apply stale_rejects (op := ⟨.grant g'.id, some g'.version, .delete⟩) (by simp [batch])
    simp [same, (grant_and_receipt ok).1]
  · rfl

theorem invalid_grant (h : r.action = none ∨ r.now ≥ g.expires ∨ r.history ≠ g.history ∨
    r.action ≠ some g.binding) : consume db g r ops = none := by
  unfold consume
  split <;> grind

/-- Versioned observations of the account and enabled client used for this code.
The account state is read at accountVersion. The client version is bound at
authorization, so changing the client's policy invalidates an outstanding code. -/
structure Code where
  id : Nat
  version : Nat
  history : Nat
  expires : Nat
  client : Nat
  clientVersion : Nat
  redirect : String
  challenge : Nat
  account : Nat
  epoch : Nat
  generation : Connection.Generation
  claims : List String
  confirmed : Bool

def Code.grant (c : Code) : Grant :=
  ⟨c.id, c.version, c.history, c.expires, .code c.id c.client c.redirect c.challenge⟩

structure Evidence where
  account : Account.State
  accountVersion : Nat
  clientEnabled : Bool
  token : Nat
  connection : Connection.State
  connectionVersion : Option Nat

def writes (c : Code) (e : Evidence) : List Op :=
  [⟨.account c.account, some e.accountVersion, .check⟩,
   ⟨.client c.client, some c.clientVersion, .check⟩,
   ⟨.connection c.account c.client, e.connectionVersion, .put⟩,
   ⟨.spent c.id, none, .put⟩, ⟨.token e.token, none, .put⟩]

def exchange (db : DB) (c : Code) (r : AttemptContext) (e : Evidence) : Option DB :=
  if e.clientEnabled && Account.accepts e.account c.account c.epoch &&
      Connection.allowed e.connection c.generation c.claims c.confirmed
  then consume db c.grant r (writes c e)
  else none

variable {c : Code} {e : Evidence}

theorem valid_exchange (ok : exchange db c r e = some next) :
    e.clientEnabled = true ∧ Account.accepts e.account c.account c.epoch = true ∧
    r.action = some (.code c.id c.client c.redirect c.challenge) ∧
    db (.account c.account) = some e.accountVersion ∧
    db (.client c.client) = some c.clientVersion ∧
    next (.token e.token) = some r.stamp ∧
    consume db c.grant r (writes c e) = some next := by
  unfold exchange at ok
  split at ok
  · rename_i h
    obtain ⟨⟨enabled, active⟩, _⟩ := by simpa only [Bool.and_eq_true] using h
    obtain ⟨_, _, action, applied⟩ := authorized ok
    have guarded := (committed applied).2.2.2.2.1
    exact ⟨enabled, active, action,
      guarded ⟨.account c.account, some e.accountVersion, .check⟩ (by simp [batch, writes]),
      guarded ⟨.client c.client, some c.clientVersion, .check⟩ (by simp [batch, writes]),
      effect (op := ⟨.token e.token, none, .put⟩) applied (by simp [batch, writes]), ok⟩
  · contradiction

/-- Connection approval takes effect in the same committed write as the
token. Its decoded payload is modeled by Connection.connect. -/
theorem connection_commit (ok : exchange db c r e = some next) :
    Connection.allowed e.connection c.generation c.claims c.confirmed ∧
    db (.connection c.account c.client) = e.connectionVersion ∧
    next (.connection c.account c.client) = some r.stamp ∧
    next (.token e.token) = some r.stamp := by
  obtain ⟨_, _, _, _, _, token, used⟩ := valid_exchange ok
  have applied := (authorized used).2.2.2
  have allowed : Connection.allowed e.connection c.generation c.claims c.confirmed := by
    unfold exchange at ok
    split at ok
    · rename_i valid
      exact (Bool.and_eq_true _ _ |>.mp valid).2
    · contradiction
  exact ⟨allowed, (committed applied).2.2.2.2.1
      ⟨.connection c.account c.client, e.connectionVersion, .put⟩ (by simp [batch, writes]),
    effect (op := ⟨.connection c.account c.client, e.connectionVersion, .put⟩)
      applied (by simp [batch, writes]), token⟩

theorem stale_connection (h : Connection.current e.connection c.generation = false ∨
    db (.connection c.account c.client) ≠ e.connectionVersion) :
    exchange db c r e = none := by
  cases ok : exchange db c r e with
  | none => rfl
  | some _ =>
    obtain ⟨allowed, guarded, _⟩ := connection_commit ok
    have := (Connection.approval_required allowed).1
    grind

theorem stale_exchange (h : db (.account c.account) ≠ some e.accountVersion ∨
    db (.client c.client) ≠ some c.clientVersion) : exchange db c r e = none := by
  cases ok : exchange db c r e with
  | none => rfl
  | some _ =>
    obtain ⟨_, _, _, a, b, _⟩ := valid_exchange ok
    exact False.elim (h.elim (· a) (· b))

theorem second_exchange_fails (ok : exchange db c r e = some next)
    (other : Evidence) (attempt : AttemptContext) : exchange next c attempt other = none := by
  obtain ⟨_, _, _, _, _, _, used⟩ := valid_exchange ok
  unfold exchange
  split
  · exact no_replay used _ rfl _ _
  · rfl

/-- One lookup by the code digest locates the issued token. The actual digest,
bindings and token reference in the spent record are trusted decoded data. -/
theorem exchange_records_origin (ok : exchange db c r e = some next) :
    next (.spent c.id) = some r.stamp ∧ next (.token e.token) = some r.stamp := by
  obtain ⟨_, _, _, _, _, token, used⟩ := valid_exchange ok
  exact ⟨effect (op := ⟨.spent c.id, none, .put⟩)
    (authorized used).2.2.2 (by simp [batch, writes]), token⟩

structure Spent where
  code : Code
  version : Nat
  token : Nat

/-- Called for a separate authenticated exchange of the same secret.
Receipt reconciliation never enters this path. -/
def revoke (db : DB) (s : Spent) (tokenVersion : Nat) (r : AttemptContext) : Option DB :=
  if r.history = s.code.history ∧ r.action = some s.code.grant.binding then
    commit db r.stamp r.budget
      [⟨.spent s.code.id, some s.version, .check⟩,
       ⟨.token s.token, some tokenVersion, .delete⟩, ⟨.receipt r.operation, none, .put⟩]
  else none

theorem replay_revoked {s : Spent} {v : Nat} (ok : revoke db s v r = some next) :
    r.history = s.code.history ∧ r.action = some s.code.grant.binding ∧
    db (.spent s.code.id) = some s.version ∧ next (.token s.token) = none := by
  unfold revoke at ok
  split at ok
  · rename_i h
    exact ⟨h.1, h.2, (committed ok).2.2.2.2.1
      ⟨.spent s.code.id, some s.version, .check⟩ (by simp),
      effect (op := ⟨.token s.token, some v, .delete⟩) ok (by simp)⟩
  · contradiction

/-- A different code cannot revoke this token, even when the same client
supplies the same redirect and verifier. A receipt lookup has no action. -/
theorem unrelated_replay_rejected (s : Spent) (v : Nat)
    (other : r.action.map Purpose.id ≠ some s.code.id) :
    revoke db s v r = none := by
  unfold revoke
  split
  · rename_i h
    exact False.elim (other (by simp [h.2, Code.grant, Purpose.id]))
  · rfl

inductive Stage where
  | link | enrollment

/-- Decode the stage from the stored record, not the requested endpoint.
Only an enrollment record can be passed to the credential replacement step. -/
structure RecoveryRecord (stage : Stage) where
  id : Nat
  version : Nat
  history : Nat
  expires : Nat
  account : Nat
  accountVersion : Nat
  email : Nat

abbrev RecoveryLink := RecoveryRecord .link
abbrev Recovery := RecoveryRecord .enrollment

def RecoveryRecord.grant {stage : Stage} (m : RecoveryRecord stage) : Grant :=
  let binding := match stage with
    | .link => Purpose.recoveryLink m.id m.email
    | .enrollment => Purpose.recover m.id m.email
  ⟨m.id, m.version, m.history, m.expires, binding⟩

/-- The link and enrollment grant share the original account binding. Only
their purpose, secret, document version and deadline change. The caller reads
the active ordinary account at the link's version before promoting the link. -/
def authorizeRecovery (db : DB) (link : RecoveryLink) (r : AttemptContext) (a : Account.State)
    (newID deadline : Nat) : Option (DB × Recovery) := do
  guard (a.id = link.account ∧ a.status = .active ∧
    Account.canRecover a (.mail link.email) ∧ r.now < deadline)
  let next ← consume db link.grant r
    [⟨.account link.account, some link.accountVersion, .check⟩, ⟨.grant newID, none, .put⟩]
  return (next, ⟨newID, r.stamp, link.history, deadline, link.account, link.accountVersion, link.email⟩)

theorem recovery_link_binding {link : RecoveryLink} {issued : Recovery} {a : Account.State}
    {newID deadline : Nat}
    (ok : authorizeRecovery db link r a newID deadline = some (next, issued)) :
    r.action = some (.recoveryLink link.id link.email) ∧
    db (.account link.account) = some link.accountVersion ∧
    next (.grant link.id) = none ∧ next (.grant issued.id) = some r.stamp ∧
    issued.account = link.account ∧ issued.email = link.email ∧
    issued.accountVersion = link.accountVersion ∧ issued.history = link.history := by
  simp only [authorizeRecovery, bind, Option.bind_eq_some_iff, pure, Option.some.injEq,
    Prod.mk.injEq] at ok
  obtain ⟨_, _, _, applied, rfl, rfl⟩ := ok
  obtain ⟨_, _, action, h⟩ := authorized applied
  exact ⟨action, (committed h).2.2.2.2.1
    ⟨.account link.account, some link.accountVersion, .check⟩ (by simp [batch]),
    (grant_and_receipt applied).1,
    effect (op := ⟨.grant newID, none, .put⟩) h (by simp [batch]), rfl, rfl, rfl, rfl⟩

def recover (db : DB) (m : Recovery) (r : AttemptContext) (a : Account.State)
    (observedVersion key : Nat) : Option (DB × Account.State) := do
  guard (a.id = m.account ∧ observedVersion = m.accountVersion)
  let newAccount ← Account.step a (.recover (.mail m.email) (some key))
  let next ← consume db m.grant r
    [⟨.account m.account, some m.accountVersion, .put⟩, ⟨.reservation key, none, .put⟩,
     ⟨.audit r.operation, none, .put⟩, ⟨.notification r.operation, none, .put⟩]
  return (next, newAccount)

theorem recovery_commit {m : Recovery} {a a' : Account.State} {version key : Nat}
    (ok : recover db m r a version key = some (next, a')) :
    r.action = some (.recover m.id m.email) ∧
    db (.account m.account) = some m.accountVersion ∧
    next (.receipt r.operation) = some r.stamp ∧ next (.audit r.operation) = some r.stamp ∧
    next (.notification r.operation) = some r.stamp := by
  simp only [recover, bind, Option.bind_eq_some_iff, pure, Option.some.injEq, Prod.mk.injEq] at ok
  obtain ⟨_, _, _, _, _, applied, rfl, rfl⟩ := ok
  obtain ⟨_, _, action, h⟩ := authorized applied
  exact ⟨action, (committed h).2.2.2.2.1
    ⟨.account m.account, some m.accountVersion, .put⟩ (by simp [batch]),
    (grant_and_receipt applied).2,
    effect (op := ⟨.audit r.operation, none, .put⟩) h (by simp [batch]),
    effect (op := ⟨.notification r.operation, none, .put⟩) h (by simp [batch])⟩

/-- Even if the mailbox returns to the original address, an intervening
account update invalidates the enrollment authorized by the earlier link. -/
theorem stale_recovery {link : RecoveryLink} {issued : Recovery} {a : Account.State}
    {newID deadline : Nat}
    (ok : authorizeRecovery db link r a newID deadline = some (next, issued))
    (later : DB) (attempt : AttemptContext) (account : Account.State) (version key : Nat)
    (changed : later (.account link.account) ≠ some link.accountVersion) :
    recover later issued attempt account version key = none := by
  obtain ⟨_, _, _, _, same, _, bound, _⟩ := recovery_link_binding ok
  cases h : recover later issued attempt account version key with
  | none => rfl
  | some result =>
    obtain ⟨store, state⟩ := result
    exact False.elim (changed (by simpa [same, bound] using (recovery_commit h).2.1))

theorem recovery_stages :
    let start : DB := fun
      | .account 7 => some 10
      | .grant 41 => some 15
      | _ => none
    let active : Account.State := ⟨7, 3, false, .active, [77], 0, false⟩
    let link : RecoveryLink := ⟨41, 15, 1, 200, 7, 10, 3⟩
    let click : AttemptContext :=
      ⟨1, 100, some (.recoveryLink 41 3), 23, 20, ⟨2048, 8192, 24, 512⟩⟩
    (do
      let (db, grant) ← authorizeRecovery start link click active 42 130
      let attempt := { click with operation := 24, stamp := 21, now := 110 }
      let replace := { attempt with action := some (.recover 42 3) }
      let stale : DB := fun k => if k = .account 7 then some 11 else db k
      let (after, account) ← recover db grant replace active 10 78
      return ((authorizeRecovery start link { click with action := none } active 42 130).isNone,
        (recover db grant attempt active 10 78).isNone,
        (recover stale grant replace active 10 78).isNone,
        (recover db grant { replace with now := 130 } active 10 78).isNone,
        account.keys, after (.grant 41), after (.grant 42),
        after (.audit 24), after (.notification 24))) =
      some (true, true, true, true, [78], none, none, some 21, some 21) := by rfl

theorem recovery_identity {m : Recovery} {a a' : Account.State} {version key : Nat}
    {t u : Identity.Ledger} {i v : String}
    (ok : recover db m r a version key = some (next, a'))
    (history : Identity.History t u) (old : t.byKey i a.id = some v) :
    next (.grant m.id) = none ∧ next (.account m.account) = some r.stamp ∧
    next (.reservation key) = some r.stamp ∧ Account.accepts a' a.id a.epoch = false ∧
    u.byKey i a'.id = some v := by
  simp only [recover, bind, Option.bind_eq_some_iff, pure, Option.some.injEq, Prod.mk.injEq] at ok
  obtain ⟨_, _, a1, changed, store, applied, rfl, rfl⟩ := ok
  have h := (authorized applied).2.2.2
  refine ⟨(grant_and_receipt applied).1,
    effect (op := ⟨.account m.account, some m.accountVersion, .put⟩) h (by simp [batch]),
    effect (op := ⟨.reservation key, none, .put⟩) h (by simp [batch]),
    (Account.recovery_revokes changed (es := []) rfl).1, ?_⟩
  rw [Account.step_id changed]
  exact Identity.history_stable history old

/-- A read of an operation receipt can confirm a decision, never issue another
token. Missing evidence after an uncertain outcome is not evidence of abort. -/
inductive Resolution where
  | confirmed | inconsistent | unresolved
  deriving DecidableEq

def reconcile (request : Nat) (storedDigest : Option Nat) : Resolution :=
  match storedDigest with
  | none => .unresolved
  | some digest => if request = digest then .confirmed else .inconsistent

theorem confirmation_requires_match (d : Nat) (stored : Option Nat) :
    reconcile d stored = .confirmed ↔ stored = some d := by
  cases stored <;> simp [reconcile] <;> grind

-- Map guarded writes to the caller of Tx.Commit. Only a definite
-- precondition failure permits revalidation for another attempt.
inductive ApplyEvidence
  | committed | failedPrecondition | unknown (stored : Option Nat)
  deriving DecidableEq

inductive CommitResult
  | success | conflict | unavailable | unknown
  deriving DecidableEq

def commitResult (request : Nat) : ApplyEvidence → CommitResult
  | .committed => .success
  | .failedPrecondition => .conflict
  | .unknown stored => match reconcile request stored with
    | .confirmed => .success
    | .inconsistent => .unavailable
    | .unresolved => .unknown

theorem conflict_iff (d : Nat) (e : ApplyEvidence) :
    commitResult d e = .conflict ↔ e = .failedPrecondition := by
  cases e <;> simp [commitResult]
  split <;> simp

theorem unknown_success_iff (d : Nat) (stored : Option Nat) :
    commitResult d (.unknown stored) = .success ↔ stored = some d := by
  rw [← confirmation_requires_match]
  simp only [commitResult]
  cases reconcile d stored <;> simp

theorem inconsistent_receipt {requested stored : Nat} (different : requested ≠ stored) :
    let result := commitResult requested (.unknown (some stored))
    result = .unavailable ∧ result ≠ .success ∧ result ≠ .conflict := by
  simp [commitResult, reconcile, different]

end Flint.Exchange
