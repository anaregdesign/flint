namespace Flint.PartitionProgress

/- Observations over two fixed partitions in a finite test. Inputs are
   counts from unique IDs and durable cursors, plus timestamps from the
   first normal head on each partition. No assumption of scheduler
   fairness, network progress or clock accuracy is proved here. -/
structure Sample where
  baseline : Nat
  submitted : Nat
  terminal : Nat
  high : Nat
  settled : Nat
  acked : Nat
  first : Nat
  retry : Nat

def complete (s : Sample) : Bool :=
  decide (0 < s.submitted ∧ s.terminal = s.submitted ∧
    s.high = s.baseline + s.submitted ∧ s.settled = s.high ∧ s.acked = s.high ∧ 0 < s.first)

def accept (a b : Sample) : Bool :=
  complete a && complete b && decide (max a.first b.first < min a.retry b.retry)

theorem settled_both (a b : Sample) (h : accept a b = true) :
    0 < a.submitted ∧ 0 < b.submitted ∧
    a.terminal = a.submitted ∧ b.terminal = b.submitted ∧
    a.settled = a.baseline + a.submitted ∧ b.settled = b.baseline + b.submitted ∧
    a.acked = a.settled ∧ b.acked = b.settled := by
  simp [accept, complete] at h
  omega

theorem both_before_retry (a b : Sample) (h : accept a b = true) :
    0 < a.first ∧ 0 < b.first ∧ a.first < a.retry ∧ b.first < b.retry ∧
    a.first < b.retry ∧ b.first < a.retry := by
  simp [accept, complete] at h
  omega

theorem progress_examples :
    let a : Sample := ⟨2, 1, 1, 3, 3, 3, 10, 20⟩
    let b : Sample := ⟨0, 2, 2, 2, 2, 2, 15, 25⟩
    accept a b = true ∧ accept a {b with first := 20} = false ∧
    accept a {b with acked := 1} = false ∧
    accept a ⟨0, 0, 0, 0, 0, 0, 15, 25⟩ = false := by decide

end Flint.PartitionProgress
