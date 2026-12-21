import Std

/-!
Public subjects with permanent reservations per issuer. URI validation,
registration authority and cryptographic unpredictability of candidates
are external obligations. The registry stores validated, exact redirects.
-/
namespace Flint.Identity

abbrev Issuer := String
abbrev Account := Nat
abbrev Sub := String

structure Registration where
  redirects : List String
  approved : Bool
  subjectType : String := "public"

def register (r : Registration) : Bool :=
  decide (r.approved = true ∧ r.subjectType = "public" ∧ r.redirects ≠ [])

theorem registration_policy {r : Registration} (ok : register r = true) :
    r.approved = true ∧ r.subjectType = "public" ∧ r.redirects ≠ [] := by
  simpa [register] using ok

theorem unsupported_rejected (r : Registration) (h : r.subjectType ≠ "public") :
    register r = false := by simp [register, h]

structure Client where
  redirects : List String
  enabled : Bool

abbrev Registry := Issuer → Nat → Option Client

def active (db : Registry) (i : Issuer) (id : Nat) : Bool :=
  ((db i id).map Client.enabled).getD false

def authorize (db : Registry) (i : Issuer) (id : Nat) (uri : String) : Bool :=
  (db i id).any fun c => c.enabled && c.redirects.contains uri

/-- A registration edit alone cannot reactivate a disabled client. -/
def save (db : Registry) (i : Issuer) (id : Nat) (r : Registration) : Option Registry :=
  if register r then
    let c := Client.mk r.redirects (((db i id).map Client.enabled).getD true)
    some fun j k => if j = i ∧ k = id then some c else db j k
  else none

def disable (db : Registry) (i : Issuer) (id : Nat) : Registry :=
  fun j k => if j = i ∧ k = id then (db j k).map fun c => {c with enabled := false} else db j k

section
variable {db db' : Registry} {i j : Issuer} {id k : Nat} {r : Registration} {c : Client}

theorem edit_preserves_enabled (prior : db i id = some c) (ok : save db i id r = some db') :
    db' i id = some {c with redirects := r.redirects} := by
  simp [save, prior] at ok
  rw [← ok.2]
  simp

theorem disabled_binding (prior : db i id = some c) :
    disable db i id i id = some {c with enabled := false} ∧
    active (disable db i id) i id = false := by
  simp [disable, active, prior]

theorem registry_isolation (other : j ≠ i ∨ k ≠ id) :
    disable db i id j k = db j k ∧
    (∀ r db', save db i id r = some db' → db' j k = db j k) := by
  constructor
  · rcases other with h | h <;> simp [disable, h]
  · intro request next ok
    simp [save] at ok
    rw [← ok.2]
    rcases other with h | h <;> simp [h]

theorem exact_redirect (uri : String) (ok : save db i id r = some db') :
    authorize db' i id uri = true ↔
      (db i id).map Client.enabled ≠ some false ∧ uri ∈ r.redirects := by
  simp [save] at ok
  rw [← ok.2]
  simp [authorize]
  cases db i id <;> simp <;> grind

end

/-- Ghost history includes retired bindings. A hit here never authorizes login. -/
abbrev Subjects := Issuer → Account → Option Sub

structure Ledger where
  byKey : Subjects
  reserved : Issuer → Sub → Option Account

def empty : Ledger := ⟨fun _ _ => none, fun _ _ => none⟩

def validSub (v : Sub) : Bool :=
  !v.isEmpty && v.length ≤ 255 && v.toList.all fun c => c.toNat < 128

structure Invariant (t : Ledger) : Prop where
  paired : ∀ i a v, t.byKey i a = some v ↔ t.reserved i v = some a
  formatted : ∀ i a v, t.byKey i a = some v → validSub v = true

theorem empty_invariant : Invariant empty := by constructor <;> simp [empty]

/-- A single atomic insertion with two absence preconditions. On a conflict the
caller rereads the committed binding or chooses another opaque candidate. -/
def allocate (t : Ledger) (i : Issuer) (a : Account) (v : Sub) : Option Ledger :=
  if validSub v = true ∧ t.byKey i a = none ∧ t.reserved i v = none then
    some {
      byKey := fun j b => if j = i ∧ b = a then some v else t.byKey j b
      reserved := fun j w => if j = i ∧ w = v then some a else t.reserved j w
    }
  else none

variable {t t' : Ledger} {i j : Issuer} {a b : Account} {v w : Sub}

theorem allocate_invariant (inv : Invariant t) (ok : allocate t i a v = some t') :
    Invariant t' := by
  unfold allocate at ok
  split at ok
  · next h =>
      obtain ⟨valid, unused, fresh⟩ := h
      cases ok
      constructor
      · intro k c x
        dsimp
        split <;> split
        · simp_all
        · next key other =>
            obtain ⟨rfl, rfl⟩ := key
            simp at other
            simpa [← inv.paired, unused] using Ne.symm other
        · next other key =>
            obtain ⟨rfl, rfl⟩ := key
            simp only [inv.paired, fresh, reduceCtorEq, false_iff, Option.some.injEq]
            exact fun acct => other ⟨rfl, acct.symm⟩
        · exact inv.paired k c x
      · intro k c x
        dsimp
        split
        · intro equal
          rw [← Option.some.inj equal]
          exact valid
        · exact inv.formatted k c x
  · contradiction

theorem allocate_writes (ok : allocate t i a v = some t') :
    t'.byKey i a = some v := by
  unfold allocate at ok
  split at ok
  · cases ok
    simp
  · contradiction

theorem allocation_isolation (ok : allocate t i a v = some t') (other : j ≠ i) :
    t'.byKey j = t.byKey j ∧ t'.reserved j = t.reserved j := by
  unfold allocate at ok
  split at ok
  · cases ok
    simp [other]
  · contradiction

theorem allocate_stable (ok : allocate t i a v = some t') (prior : t.byKey j b = some w) :
    t'.byKey j b = some w := by
  unfold allocate at ok
  split at ok
  · cases ok
    dsimp
    split <;> simp_all
  · contradiction

/-- Account changes, deletion and safe restore preserve the logical history.
Each new allocation appends to it. A stale snapshot alone cannot justify this relation. -/
inductive History (start : Ledger) : Ledger → Prop where
  | unchanged : History start start
  | append {mid next : Ledger} {i a v} :
      History start mid → allocate mid i a v = some next → History start next

theorem history_invariant (inv : Invariant t) (h : History t t') : Invariant t' := by
  induction h with
  | unchanged => exact inv
  | append _ ok ih => exact allocate_invariant ih ok

theorem history_stable (h : History t t') (prior : t.byKey i a = some v) :
    t'.byKey i a = some v := by
  induction h with
  | unchanged => exact prior
  | append _ ok ih => exact allocate_stable ok ih

theorem subject_format (inv : Invariant t) (issued : t.byKey i a = some v) :
    v ≠ "" ∧ v.length ≤ 255 ∧ ∀ c ∈ v.toList, c.toNat < 128 := by
  simpa [validSub, and_assoc] using inv.formatted i a v issued

theorem reuse_rejected (inv : Invariant t) (old : t.byKey i a = some v) :
    allocate t i b v = none := by
  simp [allocate, (inv.paired i a v).mp old]

theorem binding_pinned (old : t.byKey i a = some v) : allocate t i a w = none := by
  simp [allocate, old]

theorem unique_binding (inv : Invariant t) (left : t.byKey i a = some v)
    (right : t.byKey i b = some v) : a = b := by
  have h := ((inv.paired i a v).mp left).symm.trans ((inv.paired i b v).mp right)
  simpa using h

/-- Re-registration creates a fresh account even if the email is identical. -/
theorem fresh_account (inv : Invariant t) (retired : t.byKey i a = some v)
    (current : t.byKey i b = some w) (fresh : a ≠ b) : v ≠ w := by
  rintro rfl
  exact fresh (unique_binding inv retired current)

/-- A damaged reservation cannot be used even if the forward entry survives. -/
def lookup (ledger : Ledger) (issuer : Issuer) (account : Account) : Option Sub := do
  let value ← ledger.byKey issuer account
  if validSub value ∧ ledger.reserved issuer value = some account then some value else none

theorem lookup_iff :
    lookup t i a = some v ↔
    t.byKey i a = some v ∧ validSub v ∧ t.reserved i v = some a := by
  simp [lookup, bind, Option.bind_eq_some_iff]

def clientSubject (t : Ledger) (db : Registry) (i : Issuer) (a : Account) (id : Nat)
    (uri : String) : Option Sub :=
  if authorize db i id uri then lookup t i a else none

/-- A new client, redirect or authorization cannot change an existing subject. -/
theorem public_subject {db db' : Registry} {l r : Nat} {p q : String}
    (inv : Invariant t) (previous : clientSubject t db i a l p = some v) (later : History t t')
    (allowed : authorize db' i r q = true) :
    clientSubject t' db' i a r q = some v := by
  simp [clientSubject, lookup_iff] at previous
  have key := history_stable later previous.2.1
  have owner := ((history_invariant inv later).paired i a v).mp key
  simp [clientSubject, allowed, lookup_iff, key, owner, previous.2.2.1]

theorem issuer_separation (different : i ≠ j) (v w : Sub) : (i, v) ≠ (j, w) := by
  simp [different]

def userInfoMatches (idSub : Sub) (returned : Option Sub) : Bool := returned == some idSub

theorem userInfo_exact (idSub : Sub) (returned : Option Sub) :
    userInfoMatches idSub returned = true ↔ returned = some idSub := by simp [userInfoMatches]

namespace Scenarios

def blog := "https://blog.example/cb"
def social := "https://social.example/cb"
def partner := "https://partner.example/cb"

def client (redirects : List String) : Registration :=
  { redirects, approved := true }

theorem registration_examples :
    register (client [blog]) = true ∧
    register (client [blog, social]) = true ∧
    register (client []) = false ∧
    register {client [blog] with approved := false} = false ∧
    register {client [blog] with subjectType := "unknown"} = false := by decide

theorem registration_edits :
    (do
      let i := "https://id.example"
      let db ← save (fun _ _ => none) i 1 (client [blog])
      let before := authorize db i 1 social
      let db ← save db i 1 (client [social])
      let after := authorize db i 1 social
      let old := authorize db i 1 blog
      let edited ← save (disable db i 1) i 1 (client [blog])
      return !before && after && !old && !(authorize edited i 1 blog)) = some true := by decide

theorem independent_issuers :
    (do
      let i := "https://a.example"
      let j := "https://b.example"
      let db ← save (fun _ _ => none) i 1 (client [blog])
      let db ← save db j 1 (client [partner])
      let t ← allocate empty i 1 "X7"
      let t ← allocate t j 2 "X7"
      let a ← clientSubject t db i 1 1 blog
      let db := disable db i 1
      let b ← clientSubject t db j 2 1 partner
      return ((i, a) != (j, b), clientSubject t db i 1 1 blog, t.byKey j 1)) =
      some (true, none, none) := by decide

theorem common_identity :
    (do
      let i := "https://id.example"
      let t ← allocate empty i 1 "X7"
      let db ← save (fun _ _ => none) i 1 (client [blog])
      let db ← save db i 2 (client [social])
      let db ← save db i 3 (client [partner])
      let lookup := clientSubject t db i 1
      let x ← lookup 1 blog
      let y ← lookup 2 social
      let z ← lookup 3 partner
      return (x, y, z)) = some ("X7", "X7", "X7") := by decide

theorem collisions :
    (do
      let t ← allocate empty "https://id.example" 1 "X7"
      let insert := allocate t "https://id.example"
      return ((insert 2 "X7").isNone, (insert 1 "X8").isNone,
        (insert 2 "Y1").isSome)) = some (true, true, true) := by decide

theorem exact_case :
    userInfoMatches "X7" (some "x7") = false ∧ userInfoMatches "X7" none = false := by decide

end Scenarios

end Flint.Identity
