import Flint.Wake
open Flint.Wake

def main : IO Unit := do
  for busy in [false, true] do
    for pending in [false, true] do
      for confirmed in [false, true] do
        for outbox in [false, true] do
          let s := commit ⟨busy, pending⟩ confirmed outbox
          IO.println s!"{busy}\t{pending}\t{confirmed}\t{outbox}\t{s.pending}\t{(take s).pending}"
