import Flint.Carabiner
open Flint.Carabiner

example (s : Input) :
    storage s = true ↔ s.origin ∧ validName s.name ∧ s.document := storage_iff s
example (s : Input) : worker s = true ↔
    storage s ∧ s.publisher ∧ s.distinct ∧ (s.ingress ∨ s.lanes) := worker_iff s
example (s : Input) (h : s.distinct = false) : worker s = false := shared_rejected s h
example (s : Input) (h : s.ingress = true) :
    worker s = true ↔ storage s ∧ s.publisher ∧ s.distinct := ingress_only_for_push s h

def main : IO Unit := do
  let names := ["", "flint", "Flint", "flint-dev", "whistle.flint", "f_1", "aé", "1",
    String.ofList (List.replicate 53 'a'), String.ofList (List.replicate 54 'a')]
  for i in [:64 * names.length] do
    let s : Input := ⟨i.testBit 0, names[i / 64]!,
      i.testBit 1, i.testBit 2, i.testBit 3, i.testBit 4, i.testBit 5⟩
    IO.println s!"{i}\t{storage s}\t{worker s}"
