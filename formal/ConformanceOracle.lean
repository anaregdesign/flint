import Flint.Delivery
import Flint.Exchange

open Flint

private def effect (o : IO.FS.Handle) (label : String) (j : Outbox.Intent)
    (previous : Bool) (pid attempt now : Nat) : IO Unit := do
  let initial : Delivery.State := ⟨j, Jobs.initial⟩
  let first := Delivery.claim 60000 initial ⟨j.id, 7, ⟨0,1,0,30000,true⟩⟩
  let s := if previous then first else initial
  let p : Delivery.Push := ⟨j.id, pid, ⟨s.job.version, attempt, now, now+30000, true⟩⟩
  let next := Delivery.claim 60000 s p
  let sent := decide (next ≠ s) && Jobs.send next.job next.job.version attempt now true
  let state := match next.intent.state with
    | .accepted n => s!"accepted-{n}"
    | .pending => "pending"
    | .lookupOnly => "lookup-only"
    | .quarantined => "quarantined"
  o.putStrLn s!"{label}\t{pid}\t{attempt}\t{now}\t{sent}\t{state}\t{next.job.lastAttempt}"

-- A claim survived a lost completion. Test the original attempt, a retry,
-- a new redrive cycle and a different publication at the exact lease edge.
private def claims (o : IO.FS.Handle) : IO Unit := do
  let j : Outbox.Intent := ⟨⟨1,2,0,3⟩, 100, .accepted 7⟩
  for pid in [7, 8] do
    for (state, label) in [(Outbox.State.pending, "pending"), (.lookupOnly, "lookup-only"),
        (.accepted 7, "accepted"), (.quarantined, "quarantined")] do
      effect o label {j with state} false pid 1 0
    for attempt in [1, 2, 33] do
      for now in [0, 29999, 30000, 31000] do
        effect o "claimed" j true pid attempt now

private def receipts (o : IO.FS.Handle) : IO Unit := do
  for (mode, evidence) in [
      ("committed", Exchange.ApplyEvidence.committed), ("conflict", .failedPrecondition),
      ("confirmed", .unknown (some 7)), ("lost", .unknown none), ("different", .unknown (some 8))] do
    let verdict := match Exchange.commitResult 7 evidence with
      | .success => "success"
      | .conflict => "conflict"
      | .unknown => "unknown"
      | .unavailable => "unavailable"
    o.putStrLn s!"{mode}\t{verdict}"

private def windows (o : IO.FS.Handle) : IO Unit := do
  -- Zero in the fixture's deadline column means an untimed purge.
  for due in [0, 1, 999999, 1000000, 1000001, 1700000000123000001] do
    for stop in [0, 1, 999999, 1000000, 1999999, 2000000, 3000000, 1700000000125000001] do
      let verdict := match Push.window due (if stop = 0 then none else some stop) with
        | some (first, last) => s!"{first}/{last}"
        | none => "reject"
      o.putStrLn s!"{due}\t{stop}\t{verdict}"

def main (args : List String) : IO Unit := do
  let [dir] := args | throw (IO.userError "expected a destination directory")
  IO.FS.withFile (System.FilePath.mk dir / "claims.tsv") .write claims
  IO.FS.withFile (System.FilePath.mk dir / "receipts.tsv") .write receipts
  IO.FS.withFile (System.FilePath.mk dir / "windows.tsv") .write windows
