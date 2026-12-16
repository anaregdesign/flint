import Lean
import Flint

open Lean Elab Command System

private def reviewedSpec := "e5dae1a1557543d126dd3cb090b5ebe6a443e15e"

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
  for (name, expected) in [("administration", "a12fe7c76ec45a6eb3a2080804a4e43669510dd3"), ("admin-storage", "faccdeb9c8ad17881903957a3f3fe0d686a4de17"),
      ("client-administration", "c256e33416964ccfaa7240a5c155bce13fb2ae18"), ("localization", "861205546d609137924858a9631fb24ba00d2418")] do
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
