import Lean
import Flint

open Lean Elab Command System

private def reviewedSpec := "f04f0d0fd5f0df88c469e956ecd4e3a33ab23b5f"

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
      ("administration", "3dc0ec1bc42e2d31a0b2e1bcd24d492ab9854199"),
      ("admin-storage", "5d8c938986897e40e34e7d5c9cace5b0b8ca14be"),
      ("client-administration", "a9666fcffacf49376453492a56f5b6c88ee5d80d"),
      ("localization", "fc78b2322ba2e3c93507b54b3f0708ec99b6d49b"),
      ("connections", "58fb7b7dadf69940bc740ae5c030e8ac5defbed3"),
      ("self-service", "4925b7dc7790f586bf370b694028e2073ac88010"),
      ("shared-issuer", "6d0aa81b5298d90a9088f492acc1433240745ff2"),
      ("browser-journeys", "c35ae7f41c6cf26627b4bcc856ddf750fe9c0c32"),
      ("account-center", "d2f5eda73b7e33242994ac4b368864ab873cb13d"),
      ("access-options", "75766e923289bb11365727af30fb82b96ed09720"),
      ("oauth", "cd468be74cc102abd382119ccad1b4a6b152f254"),
      ("worker", "4b47669b55169d089721d90a0e1736d19a09518e"),
      ("scale", "126ac002b2f90917df2c9b6d95283cf5d2cc6e9a"),
      ("subscribe-many", "5a17d3f25ff99537ae84fb9eeb2b6d1203c50122"),
      ("wake", "d44416f6a92d05bde33ee5b06784e27f7bce4c06"),
      ("namespace", "eeaebe443fc557e6184d791b7b9cf666cf41607b"),
      ("carabiner", "725c939844e5d715acc942aacf846df75c258010"),
      ("platform", "0cedf0ab778a8b3634427736f9cdec1098d2015f")] do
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
