import Flint.Flow

/-!
The logical personal data retained for one account. The lifecycle machine
records history for proofs. Only the projection below describes storage.
The adapter validates the two optional browser hints independently at activation.
Later edits supply the user's own validated values.
-/
namespace Flint.UserData

inductive Field where
  | nickname | picture | locale | zoneinfo
  deriving DecidableEq

def Field.name : Field → String
  | .nickname => "nickname"
  | .picture => "picture"
  | .locale => "locale"
  | .zoneinfo => "zoneinfo"

abbrev Profile := Field → Option String

def empty : Profile := fun _ => none

def edit (p : Profile) (field : Field) (input : Option String) : Profile :=
  fun f => if f = field then input.filter (· != "") else p f

/-- Empty fields are absent. An empty profile needs no document. -/
def sparse (p : Profile) : Option Profile :=
  if [Field.nickname, .picture, .locale, .zoneinfo].any
      (fun f => (p f).isSome) then some p else none

theorem sparse_iff_empty (p : Profile) : sparse p = none ↔ ∀ f, p f = none := by
  constructor
  · intro h f
    cases f <;> simp [sparse] at h <;> simp_all
  · intro h
    simp [sparse, h]

/-- A legacy document is read through the current typed set of fields. -/
def project (fields : String → Option String) : Profile := fun f => fields f.name

theorem legacy_ignored (fields : String → Option String) (v : Option String) :
    project (fun key => if key = "preferred_username" then v else fields key) =
      project fields := by
  funext f
  cases f <;> rfl

theorem legacy_only_removed (v : Option String) :
    sparse (project (fun key => if key = "preferred_username" then v else none)) = none := by
  rw [legacy_ignored (fun _ => none), sparse_iff_empty]
  exact fun _ => rfl

theorem edit_exact (p : Profile) (field : Field) (input : Option String) :
    edit p field input field = input.filter (· != "") ∧
    ∀ other, other ≠ field → edit p field input other = p other := by
  exact ⟨by simp [edit], fun other h => by simp [edit, h]⟩

theorem empty_clears (p : Profile) (field : Field) :
    edit p field (some "") = edit p field none ∧
    (sparse (edit p field (some "")) = none ↔ ∀ other, other ≠ field → p other = none) := by
  refine ⟨rfl, ?_⟩
  rw [sparse_iff_empty]
  constructor
  · intro h other ne
    simpa [edit, ne] using h other
  · intro h other
    by_cases eq : other = field
    · subst other
      simp [edit]
    · simp [edit, eq, h other eq]

theorem clear_last (field : Field) (value : String) :
    sparse (edit (edit empty field (some value)) field none) = none := by
  rw [sparse_iff_empty]
  intro f
  by_cases eq : f = field <;> simp [edit, empty, eq]

/-- Credential IDs stand for the current WebAuthn records. Retirement keeps
the opaque account ID. The separate permanent reservations never grant access. -/
inductive Stored where
  | pending (id email : Nat) (admin : Bool)
  | enrolled (id email : Nat) (admin suspended : Bool) (keys : List Nat)
      (epoch : Nat) (recoveryLocked : Bool) (profile : Option Profile)
  | retired (id : Nat)

def store (a : Account.State) (p : Profile) : Stored :=
  match a.status with
  | .pending => .pending a.id a.email a.admin
  | .active | .suspended =>
    .enrolled a.id a.email a.admin (a.status == .suspended) a.keys a.epoch a.recoveryLocked (sparse p)
  | .deleted => .retired a.id

theorem activation_minimum {a b : Account.State} {mail key : Option Nat}
    (ok : Account.step a (.activate mail key) = some b) :
    store b empty = .enrolled b.id b.email b.admin false b.keys b.epoch b.recoveryLocked none := by
  obtain ⟨_, _, _, _, signed⟩ := Account.activation_requires_both ok
  simp [Account.canSignIn] at signed
  simp [store, signed.1, sparse, empty]

/-- The generated drawing is a local presentation of the account. It
does not initialize a picture claim. Only activation imports browser hints. -/
def initial (locale zone : Option String) : Profile
  | .locale => locale
  | .zoneinfo => zone
  | _ => none

def lifecycle (a : Account.State) (p : Profile) (event : Account.Event)
    (locale zone : Option String) : Option (Account.State × Profile) := do
  let b ← Account.step a event
  match event with
  | .activate .. => pure (b, initial locale zone)
  | .delete => pure (b, empty)
  | _ => pure (b, p)

theorem browser_fields (locale zone : Option String) :
    initial locale zone .picture = none ∧ initial locale zone .nickname = none ∧
    initial locale zone .locale = locale ∧ initial locale zone .zoneinfo = zone :=
  ⟨rfl, rfl, rfl, rfl⟩

theorem guarded_initialization (a b : Account.State) (p q : Profile)
    (mail key : Option Nat) (locale zone : Option String) :
    lifecycle a p (.activate mail key) locale zone = some (b, q) ↔
      Account.step a (.activate mail key) = some b ∧ initial locale zone = q := by
  cases h : Account.step a (.activate mail key) <;> simp [lifecycle, h]

theorem recovery_preserves (a b : Account.State) (p : Profile)
    (proof : Account.RecoveryProof) (key : Option Nat) (locale zone : Option String)
    (ok : Account.step a (.recover proof key) = some b) :
    lifecycle a p (.recover proof key) locale zone = some (b, p) := by
  simp [lifecycle, ok]

theorem deletion_minimum {a b : Account.State} (p : Profile)
    (ok : Account.step a .delete = some b) : store b p = .retired a.id := by
  simp [store, (Account.deletion_revokes ok).1, Account.step_id ok]

open Apply

/- Two plans prepared while no profile existed. Other keys, such as the
email reservation and audit event, are immaterial to the competing guards. -/
def firstEdit (id version : Nat) : List Op :=
  [⟨.account id, some version, .check⟩, ⟨.profile id, none, .put⟩]

def retireWithoutProfile (id version : Nat) : List Op :=
  [⟨.account id, some version, .put⟩, ⟨.profile id, none, .check⟩]

theorem deletion_race (db next : DB) (id version stamp later : Nat) (b cost : Budget) :
    (commit db stamp b (firstEdit id version) = some next →
      commit next later cost (retireWithoutProfile id version) = none) ∧
    (commit db stamp b (retireWithoutProfile id version) = some next →
      commit next later cost (firstEdit id version) = none) := by
  constructor
  · intro created
    apply stale_rejects (op := ⟨.profile id, none, .check⟩) (by simp [retireWithoutProfile])
    have occupied : next (.profile id) = some stamp :=
      effect (op := ⟨.profile id, none, .put⟩) created (by simp [firstEdit])
    simp [occupied]
  · intro retired
    apply stale_rejects (op := ⟨.account id, some version, .check⟩) (by simp [firstEdit])
    have updated : next (.account id) = some stamp :=
      effect (op := ⟨.account id, some version, .put⟩) retired (by simp [retireWithoutProfile])
    have advance : version < stamp := by
      unfold commit at retired
      split at retired
      · rename_i h
        simp [retireWithoutProfile, guardOK] at h
        omega
      · contradiction
    simp [updated, Nat.ne_of_gt advance]

theorem retirement_example :
    let db : DB := fun k => if k = .account 7 then some 1 else none
    let b : Budget := ⟨1024, 2048, 6, 128⟩
    (commit db 2 b (firstEdit 7 1)).isSome ∧
    (commit db 2 b (retireWithoutProfile 7 1)).isSome := by decide

inductive Claim where
  | email | emailVerified | profile (field : Field)

def Claim.scope : Claim → String
  | .profile _ => "profile"
  | _ => "email"

def Claim.name : Claim → String
  | .email => "email"
  | .emailVerified => "email_verified"
  | .profile f => f.name

inductive Value where
  | mailbox (address : Nat)
  | verified
  | text (value : String)
  deriving DecidableEq

/-- The grant is the frozen set of authorized scopes and claim names for
the token. The policy contains the current approvals and applicable consent
for the same client and user. The subject is the result of Flow.userInfo. -/
def disclose (subject : Option String) (a : Account.State) (p : Profile)
    (grant : Session.Request) (policy : Session.Policy) (c : Claim) : Option Value :=
  if subject.isSome ∧ a.status = .active ∧
     "openid" ∈ grant.scopes ∧ "openid" ∈ policy.approvedScopes ∧
     c.scope ∈ grant.scopes ∧ c.scope ∈ policy.approvedScopes ∧
     c.name ∈ grant.personal ∧ c.name ∈ policy.approvedClaims ∧
     c.name ∈ policy.consented then
    match c with
    | .email => some (.mailbox a.email)
    | .emailVerified => some .verified
    | .profile f => (p f).map Value.text
  else none

variable {subject : Option String} {a : Account.State} {p : Profile}
  {g : Session.Request} {policy : Session.Policy} {c : Claim} {v : Value}

theorem disclosure_requires_grant (ok : disclose subject a p g policy c = some v) :
    subject.isSome ∧ a.status = .active ∧
    "openid" ∈ g.scopes ∧ "openid" ∈ policy.approvedScopes ∧
    c.scope ∈ g.scopes ∧ c.scope ∈ policy.approvedScopes ∧
    c.name ∈ g.personal ∧ c.name ∈ policy.approvedClaims ∧
    c.name ∈ policy.consented := by
  unfold disclose at ok
  split at ok <;> simp_all

theorem openid_only (h : ∀ s ∈ g.scopes, s = "openid") :
    disclose subject a p g policy c = none := by
  have no : c.scope ∉ g.scopes := by
    intro requested
    have eq := h _ requested
    cases c <;> simp [Claim.scope] at eq
  simp [disclose, no]

theorem current_authority {ledger : Identity.Ledger} {issuer sector : String}
    {history now expiry : Nat} {binding : Flow.Binding}
    (ok : disclose (Flow.userInfo ledger issuer sector a history now expiry binding)
      a p g policy c = some v) :
    history = binding.history ∧ now < expiry ∧
    Account.accepts a binding.id binding.epoch = true := by
  have bound := (disclosure_requires_grant ok).1
  unfold Flow.userInfo at bound
  split at bound <;> simp_all [Flow.current]

theorem absent_omitted (f : Field) (h : p f = none) :
    disclose subject a p g policy (.profile f) = none := by
  simp [disclose, h]

theorem profile_example :
    let a : Account.State := ⟨7, 3, false, .active, [77], 0, false⟩
    let p := edit empty .nickname (some "Mika")
    let grant : Session.Request := { scopes := ["openid", "profile"], personal := ["nickname"] }
    let client : Session.Policy := ⟨grant.scopes, grant.personal, false, ["nickname"]⟩
    let read := disclose (some "X7") a p grant
    read client (.profile .nickname) = some (.text "Mika") ∧
    read { client with consented := [] } (.profile .nickname) = none ∧
    read client .email = none ∧
    disclose none a p grant client (.profile .nickname) = none := by decide

theorem email_example :
    let a : Account.State := ⟨7, 3, false, .active, [77], 0, false⟩
    let grant : Session.Request :=
      { scopes := ["openid", "email"], personal := ["email", "email_verified"] }
    let client : Session.Policy := ⟨grant.scopes, grant.personal, false, grant.personal⟩
    let read := disclose (some "X7") a empty grant
    read client .email = some (.mailbox 3) ∧
    read client .emailVerified = some .verified ∧
    read { client with approvedClaims := ["email_verified"] } .email = none ∧
    read { client with approvedScopes := ["openid"] } .email = none := by decide

end Flint.UserData
