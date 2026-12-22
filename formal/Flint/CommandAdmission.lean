/-!
Flint #82 proposal. The trace includes middleware and rejected requests.
Each token represents an actual persistent write, independent of which
handler or middleware requested it. Observing all writes is a test obligation.
-/
namespace Flint.CommandAdmission

inductive Route | synchronous | queued deriving DecidableEq
inductive Write | change | audit | touch | charge | proof | publish deriving DecidableEq

def accepts (r : Route) (xs : List Write) : Bool :=
  xs.all fun w => match r with
    | .synchronous => w != .publish
    | .queued => w == .publish

theorem single_destination {r : Route} {xs : List Write} (ok : accepts r xs)
    (published : Write.publish ∈ xs) : ∀ w ∈ xs, w = Write.publish := by
  cases r with
  | synchronous => exact False.elim (by simpa using (List.all_eq_true.mp ok _ published))
  | queued => simpa [accepts] using ok

theorem middleware :
    accepts .queued [.touch, .publish] = false ∧
    accepts .queued [.publish, .audit] = false ∧
    accepts .queued [.charge, .publish] = false ∧
    accepts .synchronous [.change, .publish] = false ∧
    accepts .synchronous [.proof, .change, .audit] = true ∧
    accepts .queued [.publish] = true := by decide

/- This projection fixes the issuer and topic. Opaque values model equality,
   not a particular digest, wire representation or encryption scheme. -/
structure Intent where
  history : Nat
  actor : Nat
  operation : Nat
  input : Nat
  deriving DecidableEq

inductive Observation | received | ambiguous | absent | collision deriving DecidableEq
inductive Advice | accepted | lookup | resend | stop deriving DecidableEq

-- A stable lower bound on first possible acceptance, in seconds. No
-- equivocation between an observed ID and the exact admitted bytes.
def advice (first now budget : Nat) (exactBytes : Bool) : Observation → Advice
  | .received => if exactBytes then .accepted else .stop
  | .ambiguous => .lookup
  | .collision => .stop
  | .absent =>
    if exactBytes && first ≤ now && now + budget < first + 604800 then
      .resend
    else .stop

theorem resend_iff (first now budget : Nat) (exactBytes : Bool) (o : Observation) :
    advice first now budget exactBytes o = .resend ↔
      o = .absent ∧ exactBytes ∧ first ≤ now ∧ now + budget < first + 604800 := by
  cases o <;> cases exactBytes <;> simp [advice]

theorem publish_boundary :
    advice 0 604795 4 true .absent = .resend ∧
    advice 0 604796 4 true .absent = .stop ∧
    advice 0 0 4 false .absent = .stop ∧
    advice 0 0 4 true .ambiguous = .lookup ∧
    advice 0 0 4 true .collision = .stop ∧
    advice 0 0 4 false .received = .stop ∧
    advice 0 0 4 true .received = .accepted := by decide

inductive Status | unknown | accepted | applied | completed | rejected deriving DecidableEq

-- A private result includes a commitment to this request's generated secret.
-- An admission notice alone supplies no result or disclosure authority.
structure Result where
  key : Intent
  status : Status
  commitment : Nat
  deriving DecidableEq

def observe (key : Intent) (admitted : Bool) (record : Option Result) : Status :=
  match record with
  | some r => if key = r.key then r.status else .unknown
  | none => if admitted then .accepted else .unknown

def disclose (key : Intent) (value now deadline : Nat) (original live : Bool)
    (record : Option Result) : Bool :=
  record.any fun r => original && live && decide (now < deadline) &&
    key == r.key && value == r.commitment && (r.status == .applied || r.status == .completed)

theorem disclosure_iff (key : Intent) (value now deadline : Nat) (original live : Bool)
    (record : Option Result) :
    disclose key value now deadline original live record ↔
      ∃ r, record = some r ∧ original ∧ live ∧ now < deadline ∧ key = r.key ∧
        value = r.commitment ∧ (r.status = .applied ∨ r.status = .completed) := by
  cases record <;> simp [disclose, and_assoc]

theorem status_precedence (r : Result) (known : Bool) :
    observe r.key known (some r) = r.status := by simp [observe]

theorem suspended_before_reply :
    let k : Intent := ⟨1,2,3,4⟩
    let record := some (Result.mk k .applied 11)
    observe k true none = .accepted ∧ observe k false none = .unknown ∧
    disclose k 11 9 10 true true record ∧
    disclose k 11 10 10 true true record = false ∧
    disclose k 11 9 10 true false record = false ∧
    disclose k 11 9 10 false true record = false ∧
    disclose k 12 9 10 true true record = false ∧
    disclose {k with input := 8} 11 9 10 true true record = false := by decide

/- Generic TTL takes signed microseconds. Flint provides non-negative
   timestamps in this projection. No truncation to the discovery index. -/
inductive Retention
  | disposable | protectedRecord | operation (replayable : Bool)
  deriving DecidableEq

def ttl (kind : Retention) (expiryNs : Option Nat) : Option Nat :=
  match kind with
  | .protectedRecord | .operation true => none
  | _ => expiryNs.map fun ns => (ns + 999) / 1000

theorem no_early_delete {kind : Retention} {ns due now : Nat}
    (selected : ttl kind (some ns) = some due) (arrived : due ≤ now) :
    ns ≤ now * 1000 := by
  cases kind with
  | operation b => cases b <;> simp [ttl] at selected <;> omega
  | _ => simp [ttl] at selected <;> omega

theorem retained (expiry : Option Nat) :
    ttl .protectedRecord expiry = none ∧ ttl (.operation true) expiry = none := by
  exact ⟨rfl, rfl⟩

-- The former millisecond index would select this row 900 microseconds early.
theorem rounding :
    1000900000 / 1000000 ≤ 1000 ∧
    ttl .disposable (some 1000900000) = some 1000900 ∧
    ttl .disposable (some 1000900001) = some 1000901 ∧
    ttl .disposable none = none := by decide

-- No worker action can originate from a timer or instance lifecycle.
inductive Trigger
  | push (authenticated : Bool)
  | startup | tick | reassignment | responseEnded
  deriving DecidableEq

def dispatch : List Trigger → Nat
  | [] => 0
  | .push true :: rest => dispatch rest + 1
  | _ :: rest => dispatch rest

theorem quiet (xs : List Trigger) :
    dispatch xs = 0 ↔ Trigger.push true ∉ xs := by
  induction xs with
  | nil => simp [dispatch]
  | cons t ts ih =>
    cases t with
    | push b => cases b <;> simp [dispatch, ih]
    | _ => simp [dispatch, ih]

theorem cold_start :
    dispatch [.startup, .reassignment, .tick, .push false, .responseEnded] = 0 ∧
    dispatch [.startup, .push true, .responseEnded] = 1 := by decide

end Flint.CommandAdmission
