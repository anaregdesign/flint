import Flint.Administration
import Flint.Localization

/-!
The adapter validates field syntax, checks certificates and resolves canonical
addresses. The stored secret below represents the contents of a protected
record. It is available only to the settings transition and mail transport.
-/
namespace Flint.MailSettings

structure Target where
  host : String
  port : Nat
  user : String
  deriving DecidableEq

inductive MinimumTLS where
  | tls12 | tls13
  deriving DecidableEq

structure Sender where
  address : String
  displayName : Option String
  deriving DecidableEq

structure Fields where
  target : Target
  minimum : MinimumTLS
  sender : Sender
  deriving DecidableEq

structure Settings where
  fields : Fields
  password : Option String
  deriving DecidableEq

inductive PasswordAction where
  | keep | replace (value : String) | clear

/-- A reset is a separate command with no submitted fields. -/
inductive Edit where
  | reset
  | update (fields : Fields) (action : PasswordAction)

/-- An override with a user but no stored password keeps a reference to
the startup credential. Never copy that password into a persistent setting. -/
def credential (env cfg : Settings) : Option String :=
  cfg.password <|> if cfg.fields.target = env.fields.target then env.password else none

def configure (env old : Settings) : Edit → Option (Option Settings)
  | .reset => some none
  | .update fields .keep =>
    if (credential env old).isSome ∧ fields.target = old.fields.target then
      some (some ⟨fields, old.password⟩)
    else none
  | .update fields (.replace value) =>
    if fields.target.user ≠ "" ∧ value ≠ "" then some (some ⟨fields, some value⟩) else none
  | .update fields .clear =>
    if fields.target.user = "" then some (some ⟨fields, none⟩) else none

theorem keep_bound (env old : Settings) (fields : Fields) (next : Option Settings) :
    configure env old (.update fields .keep) = some next ↔
    (credential env old).isSome ∧ fields.target = old.fields.target ∧
    next = some ⟨fields, old.password⟩ := by
  rw [configure]
  split <;> grind

theorem replace_requires_pair (env old : Settings) (fields : Fields) (value : String)
    (next : Option Settings) :
    configure env old (.update fields (.replace value)) = some next ↔
    fields.target.user ≠ "" ∧ value ≠ "" ∧ next = some ⟨fields, some value⟩ := by
  rw [configure]
  split <;> grind

theorem clear_requires_anonymous (env old : Settings) (fields : Fields) (next : Option Settings) :
    configure env old (.update fields .clear) = some next ↔
    fields.target.user = "" ∧ next = some ⟨fields, none⟩ := by
  rw [configure]
  split <;> grind

structure Message where
  address : String
  displayName : String
  language : Localization.Language
  payload : Nat

def snapshot (sender : Sender) (issuerName : String) (lang : Localization.Language)
    (payload : Nat) : Message :=
  ⟨sender.address, sender.displayName.getD issuerName, lang, payload⟩

theorem sender_name (address issuerName custom : String) (lang : Localization.Language)
    (payload : Nat) :
    snapshot ⟨address, none⟩ issuerName lang payload = ⟨address, issuerName, lang, payload⟩ ∧
    snapshot ⟨address, some custom⟩ issuerName lang payload = ⟨address, custom, lang, payload⟩ :=
  ⟨rfl, rfl⟩

structure State where
  issuer : String
  history : Nat
  revision : Nat
  environment : Settings
  saved : Option Settings
  proof : Option Administration.Proof
  auditActors : List Nat
  queued : List Message

def current (s : State) : Settings :=
  s.saved.getD ⟨s.environment.fields, none⟩

/-- The version models equality of the opaque token binding. The fresh revision
is a nonce supplied independently of the password by the adapter. -/
structure Version where
  issuer : String
  history : Nat
  revision : Nat
  fields : Fields
  deriving DecidableEq

def version (s : State) : Version := ⟨s.issuer, s.history, s.revision, (current s).fields⟩

def adminView (s : State) : Version × Bool × Bool :=
  (version s, s.saved.isSome, (credential s.environment (current s)).isSome)

theorem password_hidden (s : State) (fields : Fields) (a b : String) :
    adminView {s with saved := some ⟨fields, some a⟩} =
      adminView {s with saved := some ⟨fields, some b⟩} ∧
    adminView {s with environment := ⟨fields, some a⟩} =
      adminView {s with environment := ⟨fields, some b⟩} := by
  refine ⟨rfl, ?_⟩
  cases s.saved with
  | none => simp [adminView, version, current, credential]
  | some cfg =>
    by_cases same : cfg.fields.target = fields.target <;>
      cases k : cfg.password <;> simp [adminView, version, current, credential, k, same]

def save (s : State) (r : Administration.Request) (seen : Option Version)
    (fresh : Nat) (edit : Edit) : Option State := do
  if seen = some (version s) ∧ r.history = s.history ∧ fresh ≠ s.revision then
    let saved ← configure s.environment (current s) edit
    let proof ← Administration.consume r s.proof
    pure {s with saved, proof, revision := fresh, auditActors := r.user.id :: s.auditActors}
  else none

variable {s t : State} {r : Administration.Request} {seen : Option Version}
  {fresh : Nat} {edit : Edit}

theorem can_save {saved : Option Settings}
    (checked : configure s.environment (current s) edit = some saved)
    (history : r.history = s.history) (newRevision : fresh ≠ s.revision)
    (proof : Administration.consume r s.proof = some none) :
    ∃ t, save s r (some (version s)) fresh edit = some t ∧ t.saved = saved := by
  simp [save, history, newRevision, checked, proof]

theorem guarded_save (ok : save s r seen fresh edit = some t) :
    seen = some (version s) ∧ r.history = s.history ∧
    configure s.environment (current s) edit = some t.saved ∧
    Administration.consume r s.proof = some t.proof ∧ t.revision ≠ s.revision ∧
    t.auditActors = r.user.id :: s.auditActors ∧
    t.environment = s.environment ∧ t.queued = s.queued := by
  unfold save at ok
  split at ok
  · rename_i guard
    obtain ⟨saved, checked, rest⟩ := Option.bind_eq_some_iff.mp ok
    obtain ⟨proof, consumed, eq⟩ := Option.bind_eq_some_iff.mp rest
    cases eq
    exact ⟨guard.1, guard.2.1, checked, consumed, guard.2.2, rfl, rfl, rfl⟩
  · contradiction

theorem single_use (ok : save s r seen fresh edit = some t) (another : Administration.Request) :
    Administration.permits r ∧ Administration.consume another t.proof = none := by
  obtain ⟨_, _, _, consumed, _⟩ := guarded_save ok
  exact ⟨(Administration.fresh_proof consumed).1, Administration.no_reuse consumed another⟩

theorem competing_save (ok : save s r seen fresh edit = some t) (another : Administration.Request)
    (otherProof : Option Administration.Proof) (nonce : Nat) (other : Edit) :
    save {t with proof := otherProof} another seen nonce other = none := by
  obtain ⟨rfl, _, _, _, advanced, _⟩ := guarded_save ok
  have stale : version s ≠ version {t with proof := otherProof} := by
    intro eq
    exact advanced (congrArg Version.revision eq).symm
  simp [save, stale]

theorem precedence (s : State) (env setting : Settings) :
    current {s with saved := none, environment := env} = ⟨env.fields, none⟩ ∧
    current {s with saved := some setting, environment := env} = setting := ⟨rfl, rfl⟩

def lease (env cfg : Settings) : Option Settings :=
  let password := credential env cfg
  if cfg.fields.target.user ≠ "" ∧ password = none then none
  else some ⟨cfg.fields, password⟩

theorem lease_bound {env cfg transport : Settings} (ok : lease env cfg = some transport)
    (authenticated : cfg.fields.target.user ≠ "") :
    transport.fields = cfg.fields ∧ ∃ pass, transport.password = some pass ∧
      (cfg.password = some pass ∨ (cfg.password = none ∧
        cfg.fields.target = env.fields.target ∧ env.password = some pass)) := by
  simp [lease, authenticated] at ok
  obtain ⟨present, rfl⟩ := ok
  cases h : cfg.password with
  | some pass => exact ⟨rfl, pass, by simp [credential, h], Or.inl rfl⟩
  | none =>
    by_cases same : cfg.fields.target = env.fields.target
    · cases he : env.password <;> simp_all [credential]
    · simp [credential, h, same] at present

theorem startup_reference (env : Settings) (fields : Fields) :
    (fields.target = env.fields.target → env.password.isSome →
      lease env ⟨fields, none⟩ = some ⟨fields, env.password⟩) ∧
    (fields.target.user ≠ "" → fields.target ≠ env.fields.target →
      lease env ⟨fields, none⟩ = none) := by
  constructor
  · intro same available
    cases pass : env.password <;> simp_all [lease, credential]
  · intro user changed
    simp [lease, credential, user, changed]

theorem reset_follows_environment (ok : save s r seen fresh .reset = some t) (env : Settings) :
    current t = ⟨s.environment.fields, none⟩ ∧
    current {t with environment := env} = ⟨env.fields, none⟩ := by
  obtain ⟨_, _, checked, _, _, _, same, _⟩ := guarded_save ok
  have cleared : t.saved = none := (Option.some.inj checked).symm
  simp [current, cleared, same]

def enqueue (s : State) (name : String) (lang : Localization.Language) (payload : Nat) : State :=
  {s with queued := snapshot (current s).fields.sender name lang payload :: s.queued}

theorem mail_snapshot (name : String) (lang : Localization.Language) (payload : Nat)
    (ok : save (enqueue s name lang payload) r seen fresh edit = some t) :
    snapshot (current s).fields.sender name lang payload ∈ t.queued := by
  obtain ⟨_, _, _, _, _, _, _, same⟩ := guarded_save ok
  rw [same]
  exact List.mem_cons_self

/-- An attempt uses the transport resolved at lease time. The message is
already bound to its sender, language and payload. TLS levels use 12 and 13
for versions 1.2 and 1.3. A failed or absent STARTTLS has no level. -/
def required : MinimumTLS → Nat
  | .tls12 => 12
  | .tls13 => 13

def send (lease : Settings) (m : Message) (verified : Bool) (startTLS : Option Nat) :
    Option (Target × Option String × Message) := do
  let level ← startTLS
  if verified ∧ required lease.fields.minimum ≤ level then
    some (lease.fields.target, lease.password, m)
  else none

theorem verified_transport (lease : Settings) (m : Message) (verified : Bool)
    (startTLS : Option Nat) {target : Target} {secret : Option String} {sent : Message}
    (ok : send lease m verified startTLS = some (target, secret, sent)) :
    verified ∧ (∃ level, startTLS = some level ∧ 12 ≤ level ∧ required lease.fields.minimum ≤ level) ∧
    target = lease.fields.target ∧ secret = lease.password ∧ sent = m := by
  obtain ⟨level, negotiated, rest⟩ := Option.bind_eq_some_iff.mp ok
  split at rest
  · rename_i guard
    cases rest
    have minimum : 12 ≤ required lease.fields.minimum := by
      cases lease.fields.minimum <;> decide
    exact ⟨guard.1, ⟨level, negotiated, Nat.le_trans minimum guard.2, guard.2⟩, rfl, rfl, rfl⟩
  · contradiction

theorem transport_examples (lease : Settings) (m : Message) :
    send lease m true none = none ∧ send lease m false (some 13) = none ∧
    send lease m true (some 11) = none ∧
    send lease m true (some 13) = some (lease.fields.target, lease.password, m) := by
  cases h : lease.fields.minimum <;> simp [send, h, required]

end Flint.MailSettings
