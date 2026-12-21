import Lean
import Flint

open Lean Elab Command System

private def reviewedSpec := "4aa0c2c7124549ddf1e8b23d01eb218b46ff98e8"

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
      ("administration", "5cf0301b994f482c3bbc289e3cdf95c39e3a1d23"),
      ("admin-storage", "f2d9118a1544a2d448ff2cdba2f3b74b3cdcb4a9"),
      ("client-administration", "d5e11692fdca519a7319ce80edc0b79df54b5faf"),
      ("localization", "c9ede7b837e9793b05aa68a42433500398dc2638"),
      ("connections", "1ce93575964bbda1e9d3ee87ce094dbd4de8cf3c"),
      ("self-service", "eaa9d35240ab13e54fb41db902634a11ea36bb3a"),
      ("shared-issuer", "b9af5f678b5c928b0267b9eacf306949b95fb532"),
      ("browser-journeys", "ff7f3aefc99ddecda13a0c42766e0cabad5e9699"),
      ("account-center", "cc8a6166c67764fe895b0a1a00d40a74ec40705b"),
      ("access-options", "75766e923289bb11365727af30fb82b96ed09720"),
      ("oauth", "9a76629e1bd0b845d40b288327d835c1d4450b08"),
      ("worker", "fe311dd5e52b7cdb173512d4cfb80762a79057ca"),
      ("platform", "db11a04fe5265e611e9089b3907252a26893fd01")] do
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
