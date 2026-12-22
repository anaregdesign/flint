import Flint.Scale

open Flint.Scale

def operationCells (o : Operation) :=
  s!"{o.expected},{o.actual},{o.partition},{o.offset},{o.attempts},{o.terminal},{o.action},{o.first},{o.finished}"

def clockCells (c : Clock) :=
  s!"{c.before},{c.after},{c.start},{c.checked},{c.worker},{c.graph},{c.first},{c.fifth},{c.deadline}"

def main : IO Unit := do
  let a : Operation := ⟨1,1,0,7,2,1,20,10,13⟩
  let b : Operation := ⟨2,2,1,7,2,1,21,11,14⟩
  for ops in [[],[a],[a,b],[b,a],[a,a,b],[a,{b with actual:=1}],[a,{b with partition:=0}],
      [a,{b with action:=20}], [a,{b with terminal:=2}], [a,{b with attempts:=1}],
      [a,{b with first:=15}],[a,b,{b with expected:=3,actual:=3,action:=22}],
      [a,b,{b with expected:=3,actual:=3,action:=22,offset:=8}]] do
    for n in [0,1,2,9] do
      for peak in [0,1,2,3] do
        for deadline in [14,15] do
          let cells := String.intercalate ";" (ops.map operationCells)
          IO.println s!"ops\t{n},2,{peak},{deadline}\t{cells}\t{accept n 2 peak deadline ops}"
  let c : Clock := ⟨1,1,1,2,3,4,5,6,7⟩
  for row in [c,{c with before:=0},{c with after:=2},{c with checked:=0},
              {c with checked:=4},{c with worker:=5},{c with graph:=6},
              {c with fifth:=4},{c with fifth:=7},{c with fifth:=8}] do
    for ids in [[],[1,2,3,4],[1,2,3,4,5],[1,2,3,4,4],[1,2,3,4,5,6]] do
      let cells := String.intercalate "," (ids.map toString)
      IO.println s!"clock\t{clockCells row}\t{cells}\t{timed row ids}"
  let expected : List Nat := [1,2,3,4,5]
  for actual in [expected, [2,1,3,4,5], [1,2,3,4], [1,2,3,4,4], [1,2,3,4,6]] do
    let cells := String.intercalate "," (actual.map toString)
    IO.println s!"grants\t1,2,3,4,5\t{cells}\t{recipients expected actual}"
  let nine := (List.range 9).map (fun p => {a with partition:=p,expected:=p+1,actual:=p+1,action:=p+1})
  for peak in [3,4] do
    let cells := String.intercalate ";" (nine.map operationCells)
    IO.println s!"ops\t9,3,{peak},15\t{cells}\t{accept 9 3 peak 15 nine}"
