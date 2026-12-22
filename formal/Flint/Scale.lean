namespace Flint.Scale

/- Identity numbers denote equality classes assigned by the independent
   observer. Absolute timestamps, storage durability and the absence of
   unobserved traffic are external assumptions. -/
structure Operation where
  expected : Nat
  actual : Nat
  partition : Nat
  offset : Nat
  attempts : Nat
  terminal : Nat
  action : Nat
  first : Nat
  finished : Nat

def verifiedOperation (n deadline : Nat) (o : Operation) : Prop :=
  o.expected = o.actual ∧ o.partition < n ∧ 1 < o.attempts ∧ o.terminal = 1 ∧
  0 < o.action ∧ 0 < o.first ∧ o.first ≤ o.finished ∧ o.finished < deadline

instance (n d : Nat) (o : Operation) : Decidable (verifiedOperation n d o) := by
  unfold verifiedOperation
  infer_instance

def accept (n limit peak deadline : Nat) (ops : List Operation) : Bool :=
  decide (0 < n ∧ 0 < peak ∧ peak ≤ limit ∧
    (ops.map Operation.expected).Nodup ∧ (ops.map Operation.action).Nodup ∧
    (ops.map fun o => (o.partition, o.offset)).Nodup) &&
  ops.all (fun o => decide (verifiedOperation n deadline o)) &&
  (List.range n).all (fun p => ops.any (fun o => o.partition == p))

theorem coverage {n l peak d : Nat} {ops : List Operation} (h : accept n l peak d ops = true) :
    (∀ p, p < n → ∃ o ∈ ops, o.partition = p) ∧
    (∀ o ∈ ops, verifiedOperation n d o) ∧ 0 < peak ∧ peak ≤ l := by
  simp [accept] at h
  exact ⟨h.2, h.1.2, h.1.1.2.1, h.1.1.2.2.1⟩

theorem unique {n l peak d : Nat} {ops : List Operation} (h : accept n l peak d ops = true) :
    (ops.map Operation.expected).Nodup ∧ (ops.map Operation.action).Nodup ∧
    (ops.map fun o => (o.partition, o.offset)).Nodup := by
  simp only [accept, Bool.and_eq_true, decide_eq_true_eq] at h
  exact h.1.1.2.2.2

structure Clock where
  before : Nat
  after : Nat
  start : Nat
  checked : Nat
  worker : Nat
  graph : Nat
  first : Nat
  fifth : Nat
  deadline : Nat

def timed (c : Clock) (ids : List Nat) : Bool :=
  decide (0 < c.before ∧ c.before = c.after ∧ c.start ≤ c.checked ∧ c.checked ≤ c.worker ∧
          c.worker ≤ c.graph ∧ c.graph ≤ c.first ∧ c.first ≤ c.fifth ∧
          c.fifth < c.deadline ∧ ids.length = 5 ∧ ids.Nodup)

theorem preserved {c : Clock} {ids : List Nat} (h : timed c ids = true) :
    c.before = c.after ∧ c.checked ≤ c.graph ∧ c.graph ≤ c.first ∧
    c.fifth < c.deadline ∧ ids.length = 5 ∧ ids.Nodup := by
  simp only [timed, decide_eq_true_eq] at h
  exact ⟨h.2.1, Nat.le_trans h.2.2.2.1 h.2.2.2.2.1, h.2.2.2.2.2.1, h.2.2.2.2.2.2.2⟩

-- Request each grant in the fixed order of the intended mailboxes.
-- Equality of sets is insufficient when two valid links are exchanged.
def recipients (expected actual : List Nat) : Bool :=
  decide (expected.length = 5 ∧ expected.Nodup ∧ expected = actual)

theorem grants_match {expected actual : List Nat}
    (h : recipients expected actual = true) :
    expected.length = 5 ∧ expected.Nodup ∧ expected = actual := by
  simpa only [recipients, decide_eq_true_eq] using h

theorem swapped :
    recipients [1,2,3,4,5] [1,2,3,4,5] = true ∧
    recipients [1,2,3,4,5] [2,1,3,4,5] = false := by decide

theorem examples :
    let a : Operation := ⟨1,1,0,7,2,1,20,10,13⟩
    let b : Operation := ⟨2,2,1,7,2,1,21,11,14⟩
    let c : Clock := ⟨1,1,1,2,3,4,5,6,7⟩
    accept 2 2 2 15 [a,b] = true ∧ accept 2 2 2 15 [a] = false ∧
    accept 2 2 2 15 [a,{b with actual := 1}] = false ∧
    timed c [1,2,3,4,5] = true ∧ timed {c with after := 2} [1,2,3,4,5] = false ∧
    timed {c with fifth := 7} [1,2,3,4,5] = false := by decide

end Flint.Scale
