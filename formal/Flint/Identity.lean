import Std

/-!
Pairwise registration and permanent subject reservations. URI parsing, the
authenticity of the fetched sector document, the operator's control checks and
cryptographic unpredictability of candidates are external obligations.
-/
namespace Flint.Identity

abbrev Issuer := String
abbrev Account := Nat
abbrev Sector := String
abbrev Sub := String

/-- URI strings are exact. Hosts are canonicalized by the trusted URI parser. -/
structure Redirect where
  uri : String
  host : Sector
  deriving DecidableEq

/-- A parsed sector_identifier_uri and the JSON array it returned. -/
structure Manifest where
  https : Bool
  host : Sector
  uris : List String

structure Registration where
  redirects : List Redirect
  approved : Bool  -- operator checked the client and common control of this sector
  subjectType : String := "pairwise"
  manifest : Option Manifest := none

def Registration.sector (r : Registration) : Sector :=
  match r.manifest with
  | some m => m.host
  | none => (r.redirects.head?.map Redirect.host).getD ""

def Registration.covered (r : Registration) : Bool :=
  match r.manifest with
  | some m => m.https && r.redirects.all fun d => m.uris.contains d.uri
  | none => r.redirects.all fun d => d.host == r.sector

/-- The previous sector comes from the issuer's durable client registration. -/
def register (previous : Option Sector) (r : Registration) : Option Sector :=
  if r.approved = true ∧ r.subjectType = "pairwise" ∧ r.redirects ≠ [] ∧
     r.sector ≠ "" ∧ r.covered = true ∧ (previous = none ∨ previous = some r.sector)
  then some r.sector else none

theorem registration_policy {r : Registration} {p : Option Sector} {s : Sector}
    (ok : register p r = some s) :
    r.approved = true ∧ r.subjectType = "pairwise" ∧ r.redirects ≠ [] ∧
    s ≠ "" ∧ r.covered = true ∧ (p = none ∨ p = some s) ∧ r.sector = s := by
  unfold register at ok
  split at ok <;> simp_all

theorem public_rejected (r : Registration) (p : Option Sector) (h : r.subjectType = "public") :
    register p r = none := by simp [register, h]

theorem sector_pinned {r : Registration} {old s : Sector} (ok : register (some old) r = some s) :
    old = s := by
  obtain ⟨_, _, _, _, _, pinned, _⟩ := registration_policy ok
  simpa using pinned

theorem default_host {r : Registration} {p : Option Sector} {s : Sector}
    (ok : register p r = some s) (h : r.manifest = none) :
    ∀ d ∈ r.redirects, d.host = s := by
  obtain ⟨_, _, _, _, covered, _, sector⟩ := registration_policy ok
  simpa [Registration.covered, h, sector] using covered

theorem manifest_coverage {r : Registration} {p : Option Sector} {s : Sector} {m : Manifest}
    (ok : register p r = some s) (h : r.manifest = some m) :
    m.host = s ∧ m.https = true ∧ ∀ d ∈ r.redirects, d.uri ∈ m.uris := by
  obtain ⟨_, _, _, _, covered, _, sector⟩ := registration_policy ok
  exact ⟨by simpa [Registration.sector, h] using sector,
    by simpa [Registration.covered, h] using covered⟩

/-- Ghost history includes retired bindings. A hit here never authorizes login. -/
abbrev Subjects := Issuer → Account → Sector → Option Sub

structure Ledger where
  byKey : Subjects
  reserved : Issuer → Sub → Option (Account × Sector)

def empty : Ledger := ⟨fun _ _ _ => none, fun _ _ => none⟩

def validSub (v : Sub) : Bool :=
  !v.isEmpty && v.length ≤ 255 && v.toList.all fun c => c.toNat < 128

structure Invariant (t : Ledger) : Prop where
  paired : ∀ i a s v, t.byKey i a s = some v ↔ t.reserved i v = some (a, s)
  formatted : ∀ i a s v, t.byKey i a s = some v → validSub v = true

theorem empty_invariant : Invariant empty := by constructor <;> simp [empty]

/-- A single atomic insertion with two absence preconditions. On a conflict the
caller rereads the committed binding or chooses another opaque candidate. -/
def allocate (t : Ledger) (i : Issuer) (a : Account) (s : Sector) (v : Sub) : Option Ledger :=
  if validSub v = true ∧ t.byKey i a s = none ∧ t.reserved i v = none then
    some {
      byKey := fun j b d => if j = i ∧ b = a ∧ d = s then some v else t.byKey j b d
      reserved := fun j w => if j = i ∧ w = v then some (a, s) else t.reserved j w
    }
  else none

variable {t t' : Ledger} {i j : Issuer} {a b : Account} {s d : Sector} {v w : Sub}

theorem allocate_invariant (inv : Invariant t) (ok : allocate t i a s v = some t') :
    Invariant t' := by
  unfold allocate at ok
  split at ok
  · next h =>
      obtain ⟨valid, unused, fresh⟩ := h
      cases ok
      constructor
      · intro k c f x
        dsimp
        split <;> split
        · simp_all
        · next key other =>
            obtain ⟨rfl, rfl, rfl⟩ := key
            simp at other
            simpa [← inv.paired, unused] using Ne.symm other
        · next other key =>
            obtain ⟨rfl, rfl⟩ := key
            simp only [inv.paired, fresh, reduceCtorEq, false_iff, Option.some.injEq, Prod.mk.injEq]
            exact fun ⟨acct, sector⟩ => other ⟨rfl, acct.symm, sector.symm⟩
        · exact inv.paired k c f x
      · intro k c f x
        dsimp
        split
        · intro equal
          rw [← Option.some.inj equal]
          exact valid
        · exact inv.formatted k c f x
  · contradiction

theorem allocate_writes (ok : allocate t i a s v = some t') :
    t'.byKey i a s = some v := by
  unfold allocate at ok
  split at ok
  · cases ok
    simp
  · contradiction

theorem allocate_stable (ok : allocate t i a s v = some t') (prior : t.byKey j b d = some w) :
    t'.byKey j b d = some w := by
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
  | append {mid next : Ledger} {i a s v} :
      History start mid → allocate mid i a s v = some next → History start next

theorem history_invariant (inv : Invariant t) (h : History t t') : Invariant t' := by
  induction h with
  | unchanged => exact inv
  | append _ ok ih => exact allocate_invariant ih ok

theorem history_stable (h : History t t') (prior : t.byKey i a s = some v) :
    t'.byKey i a s = some v := by
  induction h with
  | unchanged => exact prior
  | append _ ok ih => exact allocate_stable ok ih

theorem subject_format (inv : Invariant t) (issued : t.byKey i a s = some v) :
    v ≠ "" ∧ v.length ≤ 255 ∧ ∀ c ∈ v.toList, c.toNat < 128 := by
  simpa [validSub, and_assoc] using inv.formatted i a s v issued

theorem reuse_rejected (inv : Invariant t) (old : t.byKey i a s = some v) :
    allocate t i b d v = none := by
  simp [allocate, (inv.paired i a s v).mp old]

theorem binding_pinned (old : t.byKey i a s = some v) : allocate t i a s w = none := by
  simp [allocate, old]

theorem unique_binding (inv : Invariant t) (left : t.byKey i a s = some v)
    (right : t.byKey i b d = some v) : a = b ∧ s = d := by
  have h := ((inv.paired i a s v).mp left).symm.trans ((inv.paired i b d v).mp right)
  simpa using h

theorem different_sectors (inv : Invariant t) (left : t.byKey i a s = some v)
    (right : t.byKey i a d = some w) (different : s ≠ d) : v ≠ w := by
  rintro rfl
  exact different (unique_binding inv left right).2

/-- Re-registration creates a fresh account even if the email is identical. -/
theorem fresh_account (inv : Invariant t) (retired : t.byKey i a s = some v)
    (current : t.byKey i b d = some w) (fresh : a ≠ b) : v ≠ w := by
  rintro rfl
  exact fresh (unique_binding inv retired current).1

def clientSubject (t : Ledger) (i : Issuer) (a : Account) (p : Option Sector)
    (r : Registration) : Option Sub :=
  (register p r).bind (t.byKey i a)

theorem shared_sector {l r : Registration} {p q : Option Sector} (t : Ledger) (i : Issuer)
    (a : Account) (left : register p l = some s) (right : register q r = some s) :
    clientSubject t i a p l = clientSubject t i a q r := by
  simp [clientSubject, left, right]

theorem issuer_separation (different : i ≠ j) (v w : Sub) : (i, v) ≠ (j, w) := by
  simp [different]

def userInfoMatches (idSub : Sub) (returned : Option Sub) : Bool := returned == some idSub

theorem userInfo_exact (idSub : Sub) (returned : Option Sub) :
    userInfoMatches idSub returned = true ↔ returned = some idSub := by simp [userInfoMatches]

namespace Scenarios

def blog : Redirect := ⟨"https://blog.example/cb", "blog.example"⟩
def social : Redirect := ⟨"https://social.example/cb", "social.example"⟩
def partner : Redirect := ⟨"https://partner.example/cb", "partner.example"⟩
def shared : Manifest := ⟨true, "group.example", [blog.uri, social.uri]⟩

def client (redirects : List Redirect) (m : Option Manifest := none) : Registration :=
  { redirects, approved := true, manifest := m }

theorem registration_examples :
    register none (client [blog]) = some "blog.example" ∧
    register none (client [blog, social]) = none ∧
    register none (client [blog, social] (some {shared with uris := [blog.uri]})) = none ∧
    register none (client [blog, social] (some {shared with https := false})) = none ∧
    register none {client [blog] with approved := false} = none ∧
    register none {client [blog] with subjectType := "public"} = none ∧
    register (some "group.example") (client [blog]) = none := by decide

theorem common_identity :
    (do
      let t ← allocate empty "https://id.example" 1 "group.example" "X7"
      let t ← allocate t "https://id.example" 1 "partner.example" "H3"
      let lookup := clientSubject t "https://id.example" 1 none
      let x ← lookup (client [blog] (some shared))
      let y ← lookup (client [social] (some shared))
      let z ← lookup (client [partner])
      return (x, y, z)) = some ("X7", "X7", "H3") := by decide

theorem collisions :
    (do
      let t ← allocate empty "https://id.example" 1 "group.example" "X7"
      let insert := allocate t "https://id.example"
      return ((insert 2 "group.example" "X7").isNone,
        (insert 1 "group.example" "X8").isNone,
        (insert 2 "group.example" "Y1").isSome)) = some (true, true, true) := by decide

theorem exact_case :
    userInfoMatches "X7" (some "x7") = false ∧ userInfoMatches "X7" none = false := by decide

end Scenarios

end Flint.Identity
