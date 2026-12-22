import Lean
import Flint

open Lean Elab Command System

private def reviewedSpec := "4c21deeb30dd11ab53dac84da016fbbbbd8613f5"

private partial def sourceModules (dir : FilePath) (parent : Name) : IO (Array Name) := do
  let mut result := #[]
  for entry in ← dir.readDir do
    if ← entry.path.isDir then
      result := result ++ (← sourceModules entry.path (.str parent entry.fileName))
    else if entry.path.extension == some "lean" then
      if let some stem := entry.path.fileStem then
        result := result.push (.str parent stem)
  return result

/- Every theorem named in a table must exist. Each model module must be
imported, referenced and free of extra axioms, even in helper declarations. -/
run_cmd do
  let hash ← IO.Process.output {cmd := "git", args := #["hash-object", "../docs/external-specification.md"]}
  unless hash.exitCode == 0 && hash.stdout.trimAscii.toString == reviewedSpec do
    throwError "Review the changed specification against the proofs before updating reviewedSpec."
  for (name, expected) in [
      ("health", "3d2f52727058d67ada7318eb03ea3cc795f5543f"),
      ("administration", "885c41542a808b5617449a7154aaf87ec9e29b81"),
      ("admin-storage", "613f3c42aa9206bb28af1daeaa9aa246c784dee0"),
      ("client-administration", "a9666fcffacf49376453492a56f5b6c88ee5d80d"),
      ("localization", "fc78b2322ba2e3c93507b54b3f0708ec99b6d49b"),
      ("connections", "58fb7b7dadf69940bc740ae5c030e8ac5defbed3"),
      ("self-service", "4925b7dc7790f586bf370b694028e2073ac88010"),
      ("shared-issuer", "4db5d32d74f27785d2db1a063932defe725727f8"),
      ("browser-journeys", "c35ae7f41c6cf26627b4bcc856ddf750fe9c0c32"),
      ("account-center", "d2f5eda73b7e33242994ac4b368864ab873cb13d"),
      ("access-options", "75766e923289bb11365727af30fb82b96ed09720"),
      ("oauth", "cd468be74cc102abd382119ccad1b4a6b152f254"),
      ("commands", "ac326901adacf08fe920e21c38198518bfa62294"),
      ("legacy-delivery", "895d02405c72e7b45397dd3aa58ef3a409aee405"),
      ("worker", "29d15753448e69e5d7f5b004d9040ab817220f59"),
      ("scale", "ccc271624ba6ec8ac762b0c25ef7bed9fb6d7f5b"),
      ("subscribe-many", "53c0d26017652c18748e13169406e3b95830bcdc"),
      ("wake", "8ce5314990f6425d2f2f9f022477aa141a0aacd3"),
      ("namespace", "27449ebe290506632a835ffcbf62a48e6551f73c"),
      ("carabiner", "0778b64bd30b91ef431508e15d604b9bff809ba9"),
      ("platform", "dd4af820818cd403ac8d7ee74969568413bb799a")] do
    let actual ← IO.Process.output {cmd := "git", args := #["hash-object", "../docs/" ++ name ++ ".md"]}
    unless actual.exitCode == 0 && actual.stdout.trimAscii.toString == expected do
      throwError "Review {name}.md against the implementation contract and proofs."
  let env ← getEnv
  let modules := env.allImportedModuleNames
  let sources ← sourceModules "Flint" `Flint
  let mut cited : NameSet := {}
  let mut covered : NameSet := {}
  let record ← IO.FS.readFile "../docs/verification.md"
  for line in record.splitOn "\n" do
    if line.startsWith "| " then
      let cells := line.splitOn "|"
      unless cells.length == 4 do throwError "Malformed verification table row: {line}"
      let claims := cells[2]!.trimAscii.toString
      if claims == "Lean theorems" || claims == "---" then continue
      for ref in claims.splitOn ", " do
        unless ref.startsWith "`" && ref.endsWith "`" do throwError "Invalid reference: {ref}"
        let name := `Flint ++ (ref.drop 1 |>.dropEnd 1 |>.toString).toName
        let some (.thmInfo _) := env.find? name | throwError "Missing theorem: {name}"
        let some idx := env.getModuleIdxFor? name | throwError "Missing module: {name}"
        cited := cited.insert name
        covered := covered.insert modules[idx.toNat]!
  for source in sources do
    unless modules.contains source && covered.contains source do
      throwError "Missing import or verification reference for {source}"
  let mut proofs : Nat := 0
  for (name, info) in env.constants.toList do
    if let some idx := env.getModuleIdxFor? name then
      if Name.isPrefixOf `Flint modules[idx.toNat]! then
        if let .axiomInfo _ := info then throwError "Unexpected axiom: {name}"
        if let .thmInfo _ := info then
          proofs := proofs + 1
          -- Generated equations and constructor facts are nested under a
          -- declaration. Audit them too, without listing them in the guide.
          unless name.isInternal || isPrivateName name || env.contains name.getPrefix ||
              cited.contains name do
            throwError "Missing verification table entry: {name}"
          for ax in ← collectAxioms name do
            unless #[`propext, `Classical.choice, `Quot.sound].contains ax do
              throwError "{name} uses an unexpected axiom: {ax}"
  unless proofs > 0 ∧ !cited.isEmpty do throwError "Missing Flint proofs or references"
  logInfo m!"Audited {proofs} theorem declarations, {cited.toList.length} named proofs in {sources.size} modules."

-- For #82 require the intended statements even if a later
-- change preserves the names but weakens one of the safety properties.
section
open Flint.CommandAdmission

example {r : Route} {xs : List Write} (valid : accepts r xs) (sent : Write.publish ∈ xs) :
    ∀ w ∈ xs, w = Write.publish := single_destination valid sent

example (key : Intent) (v now limit : Nat) (original live : Bool) (r : Option Result) :
    disclose key v now limit original live r ↔
      ∃ row, r = some row ∧ original ∧ live ∧ now < limit ∧ key = row.key ∧
        v = row.commitment ∧ (row.status = .applied ∨ row.status = .completed) :=
  disclosure_iff key v now limit original live r

example {k : Retention} {ns due now : Nat}
    (saved : ttl k (some ns) = some due) (arrived : due ≤ now) :
    ns ≤ now * 1000 := no_early_delete saved arrived

end

section
open Flint.Command

example (j : Job) (xs : List Event) : (run j xs).applications ≤ 1 := at_most_once j xs

example (j : Job) (xs : List Event) (n : Nat) (h : respond (run j xs) n = .ack) :
    (run j xs).applications = 1 ∧ ∀ id ∈ j.required, Event.confirm j.intent id ∈ xs :=
  ack_requires_success j xs n h

example (s : Flint.Command.State) (n p : Nat) :
    respond s n = .more p ↔ s.phase = .applied ∧ n < p ∧ p = s.done.length ∧ p < 2^64 :=
  continuation_iff s n p

end
