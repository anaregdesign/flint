import Flint.Jobs

open Flint Flint.Jobs

/- D2. Run two authenticated deliveries of one admitted signup. Offsets in
milliseconds, relative to admission. The external action may finish without
storing its result. The observable tuple is (ACK, send count, durable state).
The Go adapter uses the real RunJob and injects a completion write loss. -/
private def attempt (s : Row) (id now : Nat) (out : Option Outcome) : Row × Bool × Nat :=
  let d := 60000
  let r : Request := ⟨s.version, id, now, now + 30000, true⟩
  if s.closed then (s, true, 0)
  else if d ≤ now then (step d s .retire, true, 0)
  else if !claimable d s r then (s, false, 0)
  else
    let next := acquire d s r
    if !send next next.version id now true then (next, false, 0) else
    match out with
    | none => (next, false, 1)
    | some result =>
      (finish next next.version id now result,
       Push.durable (response next next.version id now result true), 1)

private def view (result : Row × Bool × Nat) : String :=
  let state := if result.1.closed then "closed" else
    if result.1.claim.isSome then "claimed" else "open"
  let ack := if result.2.1 then "ack" else "retry"
  s!"{ack}/{result.2.2}/{state}"

def main : IO Unit := do
  let results : List (String × Option Outcome) := [
    ("ok", some .success), ("temporary", some .transient),
    ("rejected", some .rejected), ("lost", none)]
  for (name, out) in results do
    let first := attempt initial 1 0 out
    for delta in [0, 1, 29999, 30000, 30001, 54000, 55000, 55001, 59999, 60000, 60001] do
      for id in [1, 2, 33] do
        for (other, second) in results do
          let next := attempt first.1 id delta second
          IO.println s!"{name}\t{delta}\t{id}\t{other}\t{view first}\t{view next}"
