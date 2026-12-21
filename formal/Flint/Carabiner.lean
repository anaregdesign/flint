namespace Flint.Carabiner

-- Raw strings and PEM files are classified at the Go boundary. Only Worker
-- loads the publisher and push credentials. No role accepts an old origin.
structure Input where
  origin : Bool
  database : Bool
  legacy : Bool
  document : Bool
  publisher : Bool
  distinct : Bool
  ingress : Bool
  lanes : Bool
  deriving DecidableEq

def storage (s : Input) := s.origin && s.database && !s.legacy && s.document

def worker (s : Input) :=
  storage s && s.publisher && s.distinct && (s.ingress || s.lanes)

theorem storage_iff (s : Input) :
    storage s = true ↔ s.origin ∧ s.database ∧ s.legacy = false ∧ s.document := by
  simp [storage, and_assoc]

theorem worker_iff (s : Input) : worker s = true ↔
    storage s ∧ s.publisher ∧ s.distinct ∧ (s.ingress ∨ s.lanes) := by
  simp [worker, and_assoc]

theorem shared_rejected (s : Input) (h : s.distinct = false) :
    worker s = false := by simp [worker, h]

theorem ingress_only_for_push (s : Input) (h : s.ingress = true) :
    worker s = true ↔ storage s ∧ s.publisher ∧ s.distinct := by
  simp [worker, h, and_assoc]

theorem supported : worker ⟨true,true,false,true,true,true,false,true⟩ = true := by decide
end Flint.Carabiner
