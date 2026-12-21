/-!
A Push handler runs on one request. Authentication and decoding abstract
the verified transport boundary and the checked Protobuf envelope. A trusted
ingress can supply evidence only if it cannot be bypassed. Claim and outcome
evidence comes from guarded application reads and commits, never the body.
The transport uses UTC milliseconds. Publish rounds nanosecond bounds inward.
-/
namespace Flint.Push

inductive Route | reconcile | mailAuth | mailNotification | events | purge deriving DecidableEq
inductive Kind | tick | continuation | mail (auth : Bool) | event | purge | termsPurge deriving DecidableEq

def route : Kind → Route
  | .tick | .continuation => .reconcile
  | .mail true => .mailAuth
  | .mail false => .mailNotification
  | .event => .events
  | .purge | .termsPurge => .purge

inductive Evidence | bearer (secret : Nat) | ingress deriving DecidableEq

structure Endpoint where
  path : Route
  required : Evidence

structure Envelope where
  verified : Option Evidence
  valid : Bool
  topic : Route
  subscription : Route
  kind : Kind -- checked logical kind, including the class of a mail job
  version : Nat
  boundTopic : Route -- topic authenticated by the canonical job digest
  pushDeadline : Nat
  leaseDeadline : Nat

def accepted (e : Endpoint) (d : Envelope) : Bool :=
  d.verified == some e.required && d.valid && d.topic == e.path &&
    d.subscription == e.path && route d.kind == e.path &&
    d.version == (if d.kind == .tick then 1 else 2) &&
    (d.kind == .tick || d.boundTopic == d.topic) &&
    0 < d.pushDeadline && d.pushDeadline ≤ d.leaseDeadline

theorem exact_scope {e : Endpoint} {d : Envelope} (ok : accepted e d) :
    d.verified = some e.required ∧ d.valid ∧ d.topic = e.path ∧
    d.subscription = e.path ∧ route d.kind = e.path ∧
    d.version = (if d.kind == .tick then 1 else 2) ∧
    (d.kind = .tick ∨ d.boundTopic = d.topic) ∧
    0 < d.pushDeadline ∧ d.pushDeadline ≤ d.leaseDeadline := by
  simpa [accepted, and_assoc] using ok

theorem mail_scope {e : Endpoint} {d : Envelope} {auth : Bool}
    (ok : accepted e d) (mail : d.kind = .mail auth) :
    d.version = 2 ∧ d.boundTopic = e.path ∧
    e.path = (if auth then Route.mailAuth else Route.mailNotification) := by
  have scope := exact_scope ok
  cases auth <;> simp [mail, route] at scope ⊢ <;> grind

-- Zero is the Whistle sentinel for no expiry. A job with a real deadline
-- must still have at least one representable instant in its wire window.
def firstMs (dueNs : Nat) := (dueNs + 999999) / 1000000
def endMs (deadlineNs : Nat) := deadlineNs / 1000000

def window (dueNs : Nat) (deadlineNs : Option Nat) : Option (Nat × Nat) :=
  let first := firstMs dueNs
  if first = 0 then none else match deadlineNs with
  | none => some (first, 0)
  | some stop => if first < endMs stop then some (first, endMs stop) else none

theorem positive_dispatch {due first last : Nat} {stop : Option Nat}
    (ok : window due stop = some (first, last)) : 0 < first ∧ first = firstMs due := by
  cases stop <;> simp [window] at ok <;> grind

theorem inward {due stop first last t : Nat}
    (wire : window due (some stop) = some (first, last)) (live : first ≤ t ∧ t < last) :
    last ≠ 0 ∧ due ≤ t * 1000000 ∧ t * 1000000 < stop := by
  have positive := positive_dispatch wire
  have nonzero : firstMs due ≠ 0 := by omega
  by_cases nonempty : firstMs due < endMs stop
  · simp [window, nonzero, nonempty] at wire
    unfold firstMs endMs at *
    omega
  · simp [window, nonzero, nonempty] at wire

theorem empty_window {due stop : Nat} (empty : endMs stop ≤ firstMs due) :
    window due (some stop) = none := by
  simp [window, Nat.not_lt.mpr empty]

theorem untimed (due : Nat) :
    window due none = some (firstMs due, 0) ↔ 0 < firstMs due := by
  simp [window, Nat.pos_iff_ne_zero]

theorem boundary_examples :
    window 0 (some 1000000) = none ∧ window 0 none = none ∧
    window 1 (some 2000000) = some (1, 2) ∧ window 1 none = some (1, 0) ∧
    window 1 (some 1999999) = none ∧ window 1000000 (some 1000000) = none := by decide

structure Request where
  started : Nat
  parentDeadline : Nat

def responseMargin : Nat := 250

-- The request includes the time spent authenticating and decoding.
def workEnd (r : Request) (d : Envelope) :=
  min (r.started + 20000) (min r.parentDeadline d.pushDeadline) - responseMargin

def dispatch (e : Endpoint) (d : Envelope) (r : Request) (now : Nat) : Bool :=
  accepted e d && r.started ≤ now && now < workEnd r d

theorem request_budget {e : Endpoint} {d : Envelope} {r : Request} {now : Nat}
    (ok : dispatch e d r now) :
    accepted e d ∧ r.started ≤ now ∧ now + responseMargin < r.started + 20000 ∧
    now + responseMargin < r.parentDeadline ∧ now + responseMargin < d.pushDeadline ∧
    now + responseMargin < d.leaseDeadline := by
  simp only [dispatch, Bool.and_eq_true, decide_eq_true_eq, workEnd, Nat.lt_sub_iff_add_lt,
    Nat.lt_min] at ok
  obtain ⟨⟨authorized, started⟩, localEnd, parent, push⟩ := ok
  exact ⟨authorized, started, localEnd, parent, push,
    Nat.lt_of_lt_of_le push (exact_scope authorized).2.2.2.2.2.2.2.2⟩

structure Claim where
  confirmed : Bool
  eligible : Bool
  leaseEnd : Nat
  jobEnd : Nat

def sendEnd (r : Request) (d : Envelope) (c : Claim) :=
  min (workEnd r d) (min c.leaseEnd c.jobEnd) - 4000

-- The dispatch test is re-evaluated at the start of external I/O.
def canSend (e : Endpoint) (d : Envelope) (r : Request) (c : Claim) (now : Nat) : Bool :=
  dispatch e d r now && (d.kind == .mail true || d.kind == .mail false || d.kind == .event) &&
    c.confirmed && c.eligible && now + 1000 ≤ sendEnd r d c

theorem send_budget {e : Endpoint} {d : Envelope} {r : Request} {c : Claim} {now : Nat}
    (ok : canSend e d r c now) :
    dispatch e d r now ∧ ((d.kind = .mail true ∨ d.kind = .mail false) ∨ d.kind = .event) ∧ c.confirmed ∧ c.eligible ∧
    now + 1000 ≤ sendEnd r d c ∧ sendEnd r d c + 4000 ≤ workEnd r d ∧
    sendEnd r d c + 4000 ≤ c.leaseEnd ∧ sendEnd r d c + 4000 ≤ c.jobEnd := by
  simp [canSend, Bool.or_eq_true, and_assoc] at ok
  obtain ⟨authorized, kind, confirmed, eligible, enough⟩ := ok
  refine ⟨authorized, kind, confirmed, eligible, enough, ?_⟩
  unfold sendEnd at *
  omega

theorem no_send_on_reconcile (e : Endpoint) (d : Envelope) (r : Request) (c : Claim)
    (now : Nat) (tick : e.path = .reconcile) : canSend e d r c now = false := by
  apply Bool.eq_false_iff.mpr
  intro ok
  obtain ⟨active, kind, _⟩ := send_budget ok
  have matched := (exact_scope (request_budget active).1).2.2.2.2.1
  rcases kind with (mail | mail) | event <;> simp_all [route]

inductive Result
  | completed | invalidated | progressed | verifiedDuplicate
  | terminal (persisted : Bool)
  | busy | temporary | early | unavailable | unknown
  deriving DecidableEq

def durable : Result → Bool
  | .completed | .invalidated | .progressed | .verifiedDuplicate => true
  | .terminal persisted => persisted
  | .busy | .temporary | .early | .unavailable | .unknown => false

-- The response code is the sole acknowledgement. All effects precede it.
def status (e : Endpoint) (d : Envelope) (r : Request) (finished : Nat) (out : Result) : Nat :=
  if d.verified ≠ some e.required then 401
  else if !accepted e d then 400
  else if dispatch e d r finished && durable out then 204 else 503

theorem ack_iff (e : Endpoint) (d : Envelope) (r : Request) (finished : Nat) (out : Result) :
    status e d r finished out = 204 ↔ dispatch e d r finished ∧ durable out := by
  have auth := @exact_scope e d
  unfold status
  split <;> simp [dispatch] <;> grind

theorem no_early_ack (e : Endpoint) (d : Envelope) (r : Request) (t : Nat) :
    status e d r t .early ≠ 204 ∧ status e d r t .unavailable ≠ 204 ∧
    status e d r t .unknown ≠ 204 ∧ status e d r t .busy ≠ 204 ∧
    status e d r t .temporary ≠ 204 ∧ status e d r t (.terminal false) ≠ 204 := by
  simp [ack_iff, durable]

theorem terminal_ack (e : Endpoint) (d : Envelope) (r : Request) (t : Nat) (saved : Bool) :
    status e d r t (.terminal saved) = 204 ↔ dispatch e d r t ∧ saved := by
  simp [ack_iff, durable]

theorem delivery_examples :
    let e : Endpoint := ⟨.mailAuth, .bearer 7⟩
    let d : Envelope := ⟨some e.required, true, e.path, e.path, .mail true, 2, e.path, 10100, 30100⟩
    let r : Request := ⟨100, 30100⟩
    canSend e d r ⟨true, true, 30100, 40100⟩ 100 ∧
    status e d r 120 .temporary = 503 ∧ status e d r 130 .busy = 503 ∧
    status e d r 140 .unknown = 503 ∧ status e d r 150 (.terminal true) = 204 ∧
    status e d r 9850 .completed = 503 ∧ status e d r 9849 .completed = 204 ∧
    status e {d with version := 1} r 120 .completed = 400 ∧
    status e {d with boundTopic := .mailNotification} r 120 .completed = 400 ∧
    status e {d with kind := .mail false} r 120 .completed = 400 := by decide

end Flint.Push
