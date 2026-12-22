import Flint.MailSettings
import Flint.UserInfo

/-!
One guarded issuer record. The adapter trims Unicode whitespace and supplies
the character checks. An opaque revision is represented by its ordinal in the
current history. The version below models equality of the full binding, not a
wire format. The UserInfo view is an arbitrary protected identity projection
at the same instant. It need not describe the administrator making the edit.
-/
namespace Flint.Appearance

inductive Theme where
  | mono | night | dawn | harbor | sakura
  deriving DecidableEq

structure Settings where
  name : String
  theme : Theme
  deriving DecidableEq

structure Submission where
  name : String
  safe : Bool
  theme : String

def parse (name : String) (safe : Bool) (theme : String) : Option Settings :=
  if safe ∧ 0 < name.length ∧ name.length ≤ 64 then
    match theme with
    | "mono" => some ⟨name, .mono⟩
    | "night" => some ⟨name, .night⟩
    | "dawn" => some ⟨name, .dawn⟩
    | "harbor" => some ⟨name, .harbor⟩
    | "sakura" => some ⟨name, .sakura⟩
    | _ => none
  else none

theorem admitted_name {name theme : String} {safe : Bool} {settings : Settings}
    (h : parse name safe theme = some settings) :
    safe ∧ 0 < name.length ∧ name.length ≤ 64 ∧ settings.name = name ∧
    theme ∈ ["mono", "night", "dawn", "harbor", "sakura"] := by
  unfold parse at h
  split at h
  · rename_i valid
    split at h <;> cases h <;> simp [valid]
  · contradiction

structure Version where
  issuer : String
  history : Nat
  revision : Nat
  settings : Settings
  deriving DecidableEq

structure State where
  view : UserInfo.View
  rpID : String
  fallback : String
  saved : Option Settings
  revision : Nat
  proof : Option Administration.Proof
  auditActors : List Nat
  queued : List MailSettings.Message

def current (s : State) : Settings := s.saved.getD ⟨s.fallback, .mono⟩

def version (s : State) : Version :=
  ⟨s.view.issuer, s.view.history, s.revision, current s⟩

def save (s : State) (r : Administration.Request) (seen : Option Version)
    (input : Submission) : Option State := do
  let value ← parse input.name input.safe input.theme
  if seen = some (version s) ∧ r.history = s.view.history ∧ s.revision + 1 < 2^64 then
    let next ← Administration.consume r s.proof
    pure {s with
      saved := some value
      revision := s.revision + 1
      proof := next
      auditActors := r.user.id :: s.auditActors}
  else none

variable {s t : State} {r : Administration.Request} {seen : Option Version}
  {input : Submission}

theorem defaults (s : State) (name : String) (value : Settings) :
    current {s with saved := none} = ⟨s.fallback, .mono⟩ ∧
    current {s with saved := some value, fallback := name} = value := ⟨rfl, rfl⟩

theorem can_save {value : Settings} (valid : parse input.name input.safe input.theme = some value)
    (same : r.history = s.view.history)
    (room : s.revision + 1 < 2^64) (proof : Administration.consume r s.proof = some none) :
    ∃ t, save s r (some (version s)) input = some t ∧ current t = value := by
  simp [save, valid, same, room, proof, current]

theorem guarded_save (ok : save s r seen input = some t) :
    seen = some (version s) ∧ r.history = s.view.history ∧
    Administration.consume r s.proof = some t.proof ∧
    parse input.name input.safe input.theme = some (current t) ∧
    t.revision = s.revision + 1 ∧ t.revision < 2^64 ∧
    t.auditActors = r.user.id :: s.auditActors ∧ t.view = s.view ∧
    t.rpID = s.rpID ∧ t.queued = s.queued := by
  obtain ⟨value, checked, rest⟩ := Option.bind_eq_some_iff.mp ok
  split at rest
  · rename_i guard
    obtain ⟨next, proof, eq⟩ := Option.bind_eq_some_iff.mp rest
    cases eq
    exact ⟨guard.1, guard.2.1, proof, checked, rfl, guard.2.2, rfl, rfl, rfl, rfl⟩
  · contradiction

theorem single_use (ok : save s r seen input = some t) (another : Administration.Request) :
    Administration.permits r ∧ Administration.consume another t.proof = none := by
  have proof := (guarded_save ok).2.2.1
  exact ⟨(Administration.fresh_proof proof).1, Administration.no_reuse proof another⟩

theorem competing_save (ok : save s r seen input = some t) (another : Administration.Request)
    (fresh : Option Administration.Proof) (other : Submission) :
    save {t with proof := fresh} another seen other = none := by
  obtain ⟨rfl, _, _, _, advanced, _⟩ := guarded_save ok
  have stale : version s ≠ version {t with proof := fresh} := by
    intro eq
    have same : s.revision = t.revision := congrArg Version.revision eq
    omega
  cases parsed : parse other.name other.safe other.theme <;> simp [save, parsed, stale]

theorem identity_unchanged (ok : save s r seen input = some t)
    (token : UserInfo.Token) (claim : UserData.Claim) (key : Nat) :
    t.rpID = s.rpID ∧ t.view.issuer = s.view.issuer ∧
    Account.canSignIn t.view.account key = Account.canSignIn s.view.account key ∧
    UserInfo.subject t.view token = UserInfo.subject s.view token ∧
    UserInfo.extra t.view token claim = UserInfo.extra s.view token claim := by
  obtain ⟨_, _, _, _, _, _, _, same, rp, _⟩ := guarded_save ok
  simp [same, rp]

def enqueue (s : State) (sender : MailSettings.Sender)
    (lang : Localization.Language) (payload : Nat) : State :=
  {s with queued := MailSettings.snapshot sender (current s).name lang payload :: s.queued}

theorem mail_snapshot (sender : MailSettings.Sender) (lang : Localization.Language) (payload : Nat)
    (ok : save (enqueue s sender lang payload) r seen input = some t) :
    MailSettings.snapshot sender (current s).name lang payload ∈ t.queued := by
  obtain ⟨_, _, _, _, _, _, _, _, _, same⟩ := guarded_save ok
  rw [same]
  exact List.mem_cons_self

theorem examples :
    parse "ID" true "mono" = some ⟨"ID", .mono⟩ ∧
    parse "ID" true "night" = some ⟨"ID", .night⟩ ∧
    parse "アカウント" true "dawn" = some ⟨"アカウント", .dawn⟩ ∧
    parse "ID" true "harbor" = some ⟨"ID", .harbor⟩ ∧
    parse "ID" true "sakura" = some ⟨"ID", .sakura⟩ ∧
    parse "" true "night" = none ∧ parse "ID" false "harbor" = none ∧
    parse "ID" true "Mono" = none ∧ parse "ID" true "custom" = none := by decide

end Flint.Appearance
