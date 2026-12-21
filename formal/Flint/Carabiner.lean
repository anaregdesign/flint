namespace Flint.Carabiner

-- Raw strings and PEM files are classified at the Go boundary. Only Worker
-- loads the publisher and push credentials. The operator supplies the same name for every role.
structure Input where
  origin : Bool
  name : String
  document : Bool
  publisher : Bool
  distinct : Bool
  ingress : Bool
  lanes : Bool
  deriving DecidableEq

def lower := "abcdefghijklmnopqrstuvwxyz".toList
def alphabet := lower ++ "0123456789-".toList

def slug : List Char → Bool
  | [] => false
  | c :: cs => lower.contains c && cs.all alphabet.contains

def component (s : List Char) : Prop :=
  ∃ c cs, s = c :: cs ∧ c ∈ lower ∧ ∀ d ∈ cs, d ∈ alphabet

theorem slug_exact (s : List Char) : slug s = true ↔ component s := by
  cases s <;> simp [slug, component, List.all_eq_true, and_assoc]

def validName (name : String) : Bool :=
  slug name.toList && decide (name.toList.length ≤ 53)

theorem exactName (name : String) :
    validName name = true ↔ component name.toList ∧ name.toList.length + 11 ≤ 64 ∧
      name.toList.length + 8 ≤ 64 := by
  simp only [validName, Bool.and_eq_true, slug_exact, decide_eq_true_eq]
  constructor
  · rintro ⟨h,le⟩
    exact ⟨h, by omega, by omega⟩
  · rintro ⟨h,le,_⟩
    exact ⟨h, by omega⟩

theorem accepted53 : validName (String.ofList (List.replicate 53 'a')) = true := by decide
theorem rejected54 : validName (String.ofList (List.replicate 54 'a')) = false := by decide
theorem rejectPhysical : validName "flashlight.flint" = false := by decide

def storage (s : Input) := s.origin && validName s.name && s.document

def worker (s : Input) :=
  storage s && s.publisher && s.distinct && (s.ingress || s.lanes)

theorem storage_iff (s : Input) :
    storage s = true ↔ s.origin ∧ validName s.name ∧ s.document := by
  simp [storage, and_assoc]

theorem worker_iff (s : Input) : worker s = true ↔
    storage s ∧ s.publisher ∧ s.distinct ∧ (s.ingress ∨ s.lanes) := by
  simp [worker, and_assoc]

theorem shared_rejected (s : Input) (h : s.distinct = false) :
    worker s = false := by simp [worker, h]

theorem ingress_only_for_push (s : Input) (h : s.ingress = true) :
    worker s = true ↔ storage s ∧ s.publisher ∧ s.distinct := by
  simp [worker, h, and_assoc]

theorem supported : worker ⟨true,"flint",true,true,true,false,true⟩ = true := by decide
end Flint.Carabiner
