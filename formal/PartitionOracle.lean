import Flint.PartitionProgress
open Flint.PartitionProgress

def samples : List Sample :=
  let a : Sample := ⟨2, 1, 1, 3, 3, 3, 10, 20⟩
  [a, ⟨0, 2, 2, 2, 2, 2, 15, 25⟩, ⟨0, 0, 0, 0, 0, 0, 15, 25⟩,
    {a with terminal := 0}, {a with settled := 2}, {a with acked := 2},
    {a with high := 4, settled := 4, acked := 4}, {a with first := 0},
    {a with first := 20, retry := 30}, {a with retry := 9}]

def fields (s : Sample) : String :=
  s!"{s.baseline}\t{s.submitted}\t{s.terminal}\t{s.high}\t{s.settled}\t{s.acked}\t{s.first}\t{s.retry}"

def main : IO Unit := do
  for a in samples do
    for b in samples do
      IO.println s!"{fields a}\t{fields b}\t{accept a b}"
