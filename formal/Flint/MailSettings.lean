import Flint.Administration
import Flint.Localization

/-!
The adapter validates syntax, certificate bundles and matching client key pairs.
Only the protected record and transport have access to the credential values.
-/
namespace Flint.MailSettings

inductive TLSMode where
  | startTLS | implicitTLS
  deriving DecidableEq

inductive Trust where
  | startup | system | custom
  deriving DecidableEq

inductive AuthMethod where
  | plain | login
  deriving DecidableEq

structure Endpoint where
  host : String
  port : Nat
  deriving DecidableEq

structure Channel where
  endpoint : Endpoint
  mode : TLSMode
  trust : Trust
  deriving DecidableEq

structure Target where
  channel : Channel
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
  auth : AuthMethod
  minimum : MinimumTLS
  sender : Sender
  deriving DecidableEq

structure Environment where
  fields : Fields
  password : Option String

structure ClientPair where
  certificate : String
  key : String

structure Settings where
  fields : Fields
  password : Option String
  roots : Option String
  client : Option ClientPair

inductive Action (α : Type) where
  | keep | replace (value : α) | clear

/-- A reset is a separate command with no submitted fields. -/
inductive Edit where
  | reset
  | update (fields : Fields) (upload : Option String)
      (password : Action String) (client : Action ClientPair)

/-- An override with a user but no stored password keeps a reference to
the startup credential. Never copy that password into a persistent setting. -/
def credential (env : Environment) (cfg : Settings) : Option String :=
  cfg.password <|> if cfg.fields.target = env.fields.target then env.password else none

def changeRoots (old : Settings) (channel : Channel) (upload : Option String) :
    Option (Option String) :=
  if channel.trust = .custom then
    if upload.isSome then some upload
    else if old.fields.target.channel.trust = .custom ∧ old.roots.isSome ∧
        channel.endpoint = old.fields.target.channel.endpoint then some old.roots
    else none
  else if upload.isSome then none else some none

theorem custom_roots (old : Settings) (channel : Channel) (bundle : String)
    (next : Option String) :
    (channel.trust = .custom →
      changeRoots old channel (some bundle) = some (some bundle) ∧
      (changeRoots old channel none = some next ↔
        old.fields.target.channel.trust = .custom ∧ old.roots.isSome ∧
        channel.endpoint = old.fields.target.channel.endpoint ∧ next = old.roots)) ∧
    (channel.trust ≠ .custom →
      changeRoots old channel (some bundle) = none ∧ changeRoots old channel none = some none) := by
  by_cases custom : channel.trust = .custom <;> simp [changeRoots, custom]
  grind

def changePassword (env : Environment) (old : Settings) (target : Target)
    (upload : Option String) : Action String → Option (Option String)
  | .keep =>
    if (credential env old).isSome ∧ target = old.fields.target ∧ upload = none then
      some old.password
    else none
  | .replace value =>
    if target.user ≠ "" ∧ value ≠ "" then some (some value) else none
  | .clear =>
    if target.user = "" then some none else none

theorem keep_bound (env : Environment) (old : Settings) (target : Target)
    (upload next : Option String) :
    changePassword env old target upload .keep = some next ↔
    (credential env old).isSome ∧ target = old.fields.target ∧ upload = none ∧
    next = old.password := by
  rw [changePassword]
  split <;> grind

theorem replace_requires_pair (env : Environment) (old : Settings) (target : Target)
    (upload next : Option String) (value : String) :
    changePassword env old target upload (.replace value) = some next ↔
    target.user ≠ "" ∧ value ≠ "" ∧ next = some value := by
  rw [changePassword]
  split <;> grind

theorem clear_requires_anonymous (env : Environment) (old : Settings) (target : Target)
    (upload next : Option String) :
    changePassword env old target upload .clear = some next ↔
    target.user = "" ∧ next = none := by
  rw [changePassword]
  split <;> grind

def changeClient (old : Settings) (channel : Channel) (upload : Option String) :
    Action ClientPair → Option (Option ClientPair)
  | .keep =>
    if old.client.isSome ∧ channel = old.fields.target.channel ∧ upload = none then
      some old.client
    else none
  | .replace pair => some (some pair)
  | .clear => some none

theorem client_bound (old : Settings) (channel : Channel) (upload : Option String)
    (next : Option ClientPair) :
    changeClient old channel upload .keep = some next ↔
    old.client.isSome ∧ channel = old.fields.target.channel ∧ upload = none ∧
    next = old.client := by
  rw [changeClient]
  split <;> grind

theorem client_changes (old : Settings) (channel : Channel) (upload : Option String)
    (pair : ClientPair) :
    changeClient old channel upload (.replace pair) = some (some pair) ∧
    changeClient old channel upload .clear = some none := ⟨rfl, rfl⟩

def configure (env : Environment) (old : Settings) : Edit → Option (Option Settings)
  | .reset => some none
  | .update fields upload password client => do
    let roots ← changeRoots old fields.target.channel upload
    let secret ← changePassword env old fields.target upload password
    let pair ← changeClient old fields.target.channel upload client
    pure (some ⟨fields, secret, roots, pair⟩)

theorem configured (env : Environment) (old next : Settings) (fields : Fields)
    (upload : Option String) (password : Action String) (client : Action ClientPair) :
    configure env old (.update fields upload password client) = some (some next) ↔
    next.fields = fields ∧ changeRoots old fields.target.channel upload = some next.roots ∧
    changePassword env old fields.target upload password = some next.password ∧
    changeClient old fields.target.channel upload client = some next.client := by
  constructor
  · intro ok
    obtain ⟨_, ca, rest⟩ := Option.bind_eq_some_iff.mp ok
    obtain ⟨_, pass, more⟩ := Option.bind_eq_some_iff.mp rest
    obtain ⟨_, cert, eq⟩ := Option.bind_eq_some_iff.mp more
    cases eq
    exact ⟨rfl, ca, pass, cert⟩
  · rintro ⟨same, ca, pass, cert⟩
    subst fields
    simp [configure, ca, pass, cert]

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
  environment : Environment
  saved : Option Settings
  proof : Option Administration.Proof
  auditActors : List Nat
  queued : List Message

def current (s : State) : Settings :=
  s.saved.getD ⟨s.environment.fields, none, none, none⟩

/-- The version models equality of the opaque token binding. The fresh revision
is a nonce supplied independently of all secret material by the adapter. -/
structure Version where
  issuer : String
  history : Nat
  revision : Nat
  fields : Fields
  deriving DecidableEq

def version (s : State) : Version := ⟨s.issuer, s.history, s.revision, (current s).fields⟩

def adminView (s : State) : Version × Bool × Bool × Bool :=
  (version s, s.saved.isSome, (credential s.environment (current s)).isSome,
    (current s).client.isSome)

theorem material_hidden (s : State) (cfg : Settings) (a b : ClientPair) (ca : Option String) :
    adminView {s with saved := some {cfg with client := some a}} =
      adminView {s with saved := some {cfg with client := some b, roots := ca}} ∧
    adminView {s with saved := some cfg} =
      adminView {s with saved := some {cfg with roots := ca}} := ⟨rfl, rfl⟩

theorem password_hidden (s : State) (cfg : Settings) (fields : Fields) (a b : String) :
    adminView {s with saved := some {cfg with password := some a}} =
      adminView {s with saved := some {cfg with password := some b}} ∧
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

theorem precedence (s : State) (env : Environment) (setting : Settings) :
    current {s with saved := none, environment := env} = ⟨env.fields, none, none, none⟩ ∧
    current {s with saved := some setting, environment := env} = setting := ⟨rfl, rfl⟩

def lease (env : Environment) (cfg : Settings) : Option Settings :=
  let password := credential env cfg
  if cfg.fields.target.user ≠ "" ∧ password = none then none
  else some {cfg with password}

theorem lease_bound {env : Environment} {cfg transport : Settings}
    (ok : lease env cfg = some transport) :
    transport = {cfg with password := credential env cfg} ∧
    (cfg.fields.target.user ≠ "" → ∃ pass, transport.password = some pass ∧
      (cfg.password = some pass ∨ (cfg.password = none ∧
        cfg.fields.target = env.fields.target ∧ env.password = some pass))) := by
  constructor
  · simp only [lease] at ok
    split at ok
    · contradiction
    · exact (Option.some.inj ok).symm
  intro authenticated
  simp [lease, authenticated] at ok
  obtain ⟨present, rfl⟩ := ok
  cases h : cfg.password with
  | some pass => exact ⟨pass, by simp [credential, h], Or.inl rfl⟩
  | none =>
    by_cases same : cfg.fields.target = env.fields.target
    · cases he : env.password <;> simp_all [credential]
    · simp [credential, h, same] at present

theorem startup_reference (env : Environment) (fields : Fields) (client : Option ClientPair) :
    (fields.target = env.fields.target → env.password.isSome →
      lease env ⟨fields, none, none, client⟩ = some ⟨fields, env.password, none, client⟩) ∧
    (fields.target.user ≠ "" → fields.target ≠ env.fields.target →
      lease env ⟨fields, none, none, client⟩ = none) := by
  constructor
  · intro same available
    cases pass : env.password <;> simp_all [lease, credential]
  · intro user changed
    simp [lease, credential, user, changed]

theorem reset_follows_environment (ok : save s r seen fresh .reset = some t) (env : Environment) :
    current t = ⟨s.environment.fields, none, none, none⟩ ∧
    current {t with environment := env} = ⟨env.fields, none, none, none⟩ := by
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
for versions 1.2 and 1.3. A failed or absent handshake has no level. -/
def required : MinimumTLS → Nat
  | .tls12 => 12
  | .tls13 => 13

/-- The result records the local transport and message used for delivery.
Verification uses the leased trust policy. A configured client pair must be
presented during the handshake. AUTH capabilities are those advertised
after TLS. Anonymous delivery needs no AUTH mechanism. -/
def send (lease : Settings) (m : Message) (verified presented : Bool) (mode : TLSMode)
    (negotiated : Option Nat) (advertised : List AuthMethod) : Option (Settings × Message) := do
  let level ← negotiated
  if verified ∧ mode = lease.fields.target.channel.mode ∧ required lease.fields.minimum ≤ level ∧
      (lease.client.isSome → presented) ∧
      (lease.fields.target.user = "" ∨ lease.fields.auth ∈ advertised) then
    some (lease, m)
  else none

theorem verified_transport (lease : Settings) (m : Message) (verified presented : Bool)
    (mode : TLSMode) (negotiated : Option Nat) (advertised : List AuthMethod)
    {used : Settings} {sent : Message}
    (ok : send lease m verified presented mode negotiated advertised = some (used, sent)) :
    verified ∧ mode = lease.fields.target.channel.mode ∧
    (∃ level, negotiated = some level ∧ 12 ≤ level ∧ required lease.fields.minimum ≤ level) ∧
    (lease.client.isSome → presented) ∧
    (lease.fields.target.user = "" ∨ lease.fields.auth ∈ advertised) ∧
    used = lease ∧ sent = m := by
  obtain ⟨level, agreed, rest⟩ := Option.bind_eq_some_iff.mp ok
  split at rest
  · rename_i guard
    cases rest
    obtain ⟨valid, same, floor, client, auth⟩ := guard
    have minimum : 12 ≤ required lease.fields.minimum := by
      cases lease.fields.minimum <;> decide
    exact ⟨valid, same, ⟨level, agreed, Nat.le_trans minimum floor, floor⟩, client, auth, rfl, rfl⟩
  · contradiction

theorem transport_examples (lease : Settings) (m : Message) :
    let mode := lease.fields.target.channel.mode
    let methods := [lease.fields.auth]
    send lease m true true mode none methods = none ∧
    send lease m false true mode (some 13) methods = none ∧
    send lease m true true mode (some 11) methods = none ∧
    (lease.client.isSome → send lease m true false mode (some 13) methods = none) ∧
    (lease.fields.target.user ≠ "" → send lease m true true mode (some 13) [] = none) ∧
    send lease m true true mode (some 13) methods = some (lease, m) := by
  cases h : lease.fields.minimum <;> simp [send, h, required] <;> grind

end Flint.MailSettings
