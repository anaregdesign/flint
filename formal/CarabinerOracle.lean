import Flint.Carabiner
open Flint.Carabiner

example (s : Input) :
    storage s = true ↔ s.origin ∧ s.database ∧ s.legacy = false ∧ s.document := storage_iff s
example (s : Input) : worker s = true ↔
    storage s ∧ s.publisher ∧ s.distinct ∧ (s.ingress ∨ s.lanes) := worker_iff s
example (s : Input) (h : s.distinct = false) : worker s = false := shared_rejected s h
example (s : Input) (h : s.ingress = true) :
    worker s = true ↔ storage s ∧ s.publisher ∧ s.distinct := ingress_only_for_push s h

def main : IO Unit := do
  for i in [:256] do
    let s : Input := ⟨i.testBit 0, i.testBit 1, i.testBit 2, i.testBit 3,
      i.testBit 4, i.testBit 5, i.testBit 6, i.testBit 7⟩
    IO.println s!"{i}\t{storage s}\t{worker s}"
