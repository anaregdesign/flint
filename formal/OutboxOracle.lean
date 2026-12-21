import Flint.Outbox

open Flint.Outbox

-- Unix nanoseconds. Include both sides of #63's millisecond examples,
-- the exact nanosecond boundary, clock rollback and the outer deadline.
def main : IO Unit := do
  let first := 1700000001000000000
  let limit := first + window - budget
  let times := [first - 1, first, first + 1000000, first + 60000000000,
    limit - 1000000, limit - 1, limit, limit + 1,
    first + window - 1000000, first + window, first + window + 1, first + window + 1000000]
  let id : Identity := ⟨10, 20, 0, 30⟩
  for (state, label) in [(State.pending, "pending"), (.lookupOnly, "lookup-only"),
      (.accepted 42, "accepted"), (.quarantined, "quarantined")] do
    for (e, evidence) in [(Evidence.fresh, "fresh"), (.unknown, "unknown"),
        (.missing, "missing")] do
      for now in times do
        let action := match plan ⟨id, first, state⟩ now e with
          | .publish ref => if ref = id then "publish" else "changed-reference"
          | .lookup => "lookup"
          | .latch => "latch"
          | .stop => "stop"
        IO.println s!"{label}\t{first}\t{now}\t{evidence}\t{action}"
