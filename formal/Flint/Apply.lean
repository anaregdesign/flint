import Flint.Startup

/-!
Projection of one Flashlight history onto document presence and update times.
Fixed issuer and Namespace incarnation. A key includes its collection. The server
supplies a fresh stamp for all puts. Its hidden deletion markers, payloads, and
transaction implementation are outside this projection. We model only Flint's
guarded operations. A definite rejection is distinct from a lost reply.
-/
namespace Flint.Apply

inductive Key where
  | account (id : Nat)
  | profile (id : Nat)
  | client (id : Nat)
  | connection (account client : Nat)
  | grant (id : Nat)
  | spent (id : Nat)
  | token (id : Nat)
  | receipt (id : Nat)
  | audit (operation : Nat)
  | notification (operation : Nat)
  | reservation (id : Nat)
  | subject (account : Nat)
  | owner (sub : String)
  deriving DecidableEq

abbrev DB := Key → Option Nat

inductive Change where
  | check | put | delete
  deriving DecidableEq

structure Op where
  key : Key
  expected : Option Nat  -- none means Exists(false), some t means UpdatedAt(t)
  change : Change
  deriving DecidableEq

structure Budget where
  rpcBytes : Nat
  hitchBytes : Nat
  expandedOps : Nat
  maxDocumentBytes : Nat  -- largest resulting Protobuf MapValue body

def fits (b : Budget) : Bool :=
  decide (b.rpcBytes ≤ 4194304 ∧ b.hitchBytes ≤ 4194304 ∧ b.expandedOps ≤ 128 ∧
    b.maxDocumentBytes ≤ 262144)

def guardOK (db : DB) (stamp : Nat) (op : Op) : Bool :=
  decide (db op.key = op.expected) &&
  match op.change, op.expected with
  | .put, some old => decide (old < stamp)
  | .put, none => true
  | .check, _ => true
  | .delete, some _ => true
  | .delete, none => false

def changes (db : DB) (stamp : Nat) : List Op → DB
  | [] => db
  | op :: ops => fun k =>
    if op.key = k then
      match op.change with
      | .check => db k
      | .put => some stamp
      | .delete => none
    else changes db stamp ops k

def commit (db : DB) (stamp : Nat) (b : Budget) (ops : List Op) : Option DB :=
  if fits b && decide (0 < ops.length ∧ ops.length ≤ 32 ∧ (ops.map Op.key).Nodup) &&
     ops.all (guardOK db stamp) then some (changes db stamp ops)
  else none

variable {db next : DB} {stamp : Nat} {b : Budget} {ops : List Op} {op : Op}

theorem committed (ok : commit db stamp b ops = some next) :
    fits b = true ∧ 0 < ops.length ∧ ops.length ≤ 32 ∧ (ops.map Op.key).Nodup ∧
    (∀ x ∈ ops, db x.key = x.expected) ∧ next = changes db stamp ops := by
  unfold commit at ok
  split at ok
  · rename_i valid
    simp only [Bool.and_eq_true, decide_eq_true_eq, List.all_eq_true] at valid
    refine ⟨valid.1.1, valid.1.2.1, valid.1.2.2.1, valid.1.2.2.2, ?_, (Option.some.inj ok).symm⟩
    intro x hx
    have h := valid.2 x hx
    simp only [guardOK, Bool.and_eq_true, decide_eq_true_eq] at h
    exact h.1
  · contradiction

theorem stale_rejects (mem : op ∈ ops) (stale : db op.key ≠ op.expected) :
    commit db stamp b ops = none := by
  cases h : commit db stamp b ops with
  | none => rfl
  | some _ => exact False.elim (stale ((committed h).2.2.2.2.1 _ mem))

theorem over_budget (h : fits b = false) : commit db stamp b ops = none := by
  simp [commit, h]

/-- A small batch and valid transaction size cannot excuse an oversized document. -/
theorem document_limit (h : 262144 < b.maxDocumentBytes) :
    commit db stamp b ops = none :=
  over_budget (by simp [fits, Nat.not_le_of_gt h])

theorem invalid_shape (h : ops = [] ∨ 32 < ops.length ∨ ¬(ops.map Op.key).Nodup) :
    commit db stamp b ops = none := by
  cases applied : commit db stamp b ops with
  | none => rfl
  | some _ =>
    obtain ⟨_, pos, len, unique, _⟩ := committed applied
    rcases h with rfl | long | dup
    · simp at pos
    · exact False.elim (Nat.not_lt_of_ge len long)
    · contradiction

private theorem changed (unique : (ops.map Op.key).Nodup) (mem : op ∈ ops) :
    changes db stamp ops op.key =
      match op.change with
      | .check => db op.key
      | .put => some stamp
      | .delete => none := by
  induction ops with
  | nil => contradiction
  | cons hd tl ih =>
    simp only [List.map_cons, List.nodup_cons] at unique
    rcases List.mem_cons.mp mem with rfl | ht
    · simp [changes]
    · have ne : hd.key ≠ op.key := fun eq =>
        unique.1 (eq.symm ▸ List.mem_map_of_mem ht)
      simp only [changes, ite_eq_right ne]
      exact ih unique.2 ht

theorem effect (ok : commit db stamp b ops = some next) (mem : op ∈ ops) :
    next op.key = match op.change with
      | .check => db op.key
      | .put => some stamp
      | .delete => none := by
  rw [(committed ok).2.2.2.2.2]
  exact changed (committed ok).2.2.2.1 mem

/-- One endpoint serves multiple Namespaces. Only a registered Namespace
can return an observation, including an explicit observation of absence. -/
abbrev Endpoint := String → Option DB

def readAt (server : Endpoint) (cfg : Startup.Runtime) (key : Key) : Option (Option Nat) :=
  (server cfg.namespaceName).map (fun rows => rows key)

def commitAt (server : Endpoint) (cfg : Startup.Runtime)
    (stamp : Nat) (b : Budget) (ops : List Op) : Option Endpoint := do
  let rows ← server cfg.namespaceName
  let updated ← commit rows stamp b ops
  return fun name => if name = cfg.namespaceName then some updated else server name

variable {server updated : Endpoint} {cfg : Startup.Runtime}

theorem unregistered (missing : server cfg.namespaceName = none) (key : Key) :
    readAt server cfg key = none ∧ commitAt server cfg stamp b ops = none := by
  simp [readAt, commitAt, missing]

theorem observed_absence {key : Key} :
    readAt server cfg key = some none ↔
      ∃ rows, server cfg.namespaceName = some rows ∧ rows key = none := by
  cases h : server cfg.namespaceName <;> simp [readAt, h]

/-- All guards use the selected Namespace, the batch has exactly its
specified effect there and every other Namespace stays unchanged. -/
theorem scoped_commit (ok : commitAt server cfg stamp b ops = some updated) :
    (∀ x ∈ ops, readAt server cfg x.key = some x.expected) ∧
    (∃ rows, server cfg.namespaceName = some rows ∧
      updated cfg.namespaceName = some (changes rows stamp ops)) ∧
    (∀ name, name ≠ cfg.namespaceName → updated name = server name) := by
  cases found : server cfg.namespaceName with
  | none => simp [commitAt, found] at ok
  | some rows =>
    cases result : commit rows stamp b ops with
    | none => simp [commitAt, found, result] at ok
    | some after =>
      simp [commitAt, found, result] at ok
      subst updated
      obtain ⟨_, _, _, _, guards, rfl⟩ := committed result
      refine ⟨?_, ⟨rows, rfl, by simp⟩, ?_⟩
      · intro x hx
        simp [readAt, found, guards x hx]
      · intro name different
        simp [different]

/-- Two first writers contend on the same key, even across replicas. -/
theorem single_reservation {k : Key} {other : List Op} {t : Nat} {cost : Budget}
    (first : commit db stamp b ops = some next) (claim : Op.mk k none .put ∈ ops)
    (again : Op.mk k none .put ∈ other) : commit next t cost other = none := by
  apply stale_rejects again
  have occupied : next k = some stamp := effect first claim
  simp [occupied]

/-- Any finite schedule after a grant is issued. A failed batch is a stutter.
A fresh grant must use a fresh key. Count successful guarded deletions only. -/
structure Attempt where
  stamp : Nat
  cost : Budget
  ops : List Op

def erases (k : Key) (xs : List Op) : Bool :=
  xs.any fun op => decide (op.key = k ∧ op.change = .delete)

def successes (k : Key) (db : DB) : List Attempt → Nat
  | [] => 0
  | a :: rest =>
    match commit db a.stamp a.cost a.ops with
    | none => successes k db rest
    | some db' => (if erases k a.ops then 1 else 0) + successes k db' rest

private theorem remains_absent {k : Key} (absent : db k = none)
    (fresh : ∀ op ∈ ops, op.key = k → op.change ≠ .put) :
    changes db stamp ops k = none := by
  induction ops with
  | nil => exact absent
  | cons hd tl ih =>
    by_cases e : hd.key = k
    · have ne := fresh hd (by simp) e
      cases h : hd.change <;> simp_all [changes]
    · simp only [changes, ite_eq_right e]
      exact ih (fun op mem => fresh op (List.mem_cons_of_mem _ mem))

theorem at_most_once (k : Key) (trace : List Attempt)
    (fresh : ∀ a ∈ trace, ∀ op ∈ a.ops, op.key = k → op.change ≠ .put) :
    successes k db trace ≤ (if (db k).isSome then 1 else 0) := by
  induction trace generalizing db with
  | nil => simp [successes]
  | cons a rest ih =>
    have tail {d : DB} := ih (db := d) (fun x mem => fresh x (List.mem_cons_of_mem _ mem))
    simp only [successes]
    split
    · apply tail
    · rename_i db' ok
      have bound := tail (d := db')
      by_cases erased : erases k a.ops = true
      · rw [ite_eq_left erased]
        obtain ⟨x, hx, rfl, del⟩ := (show ∃ op ∈ a.ops, op.key = k ∧ op.change = .delete by
          simpa [erases] using erased)
        have gone := effect ok hx
        rw [del] at gone
        have valid : guardOK db a.stamp x = true := by
          unfold commit at ok
          split at ok
          · rename_i cond
            exact List.all_eq_true.mp (Bool.and_eq_true _ _ |>.mp cond).2 _ hx
          · contradiction
        cases e : x.expected <;> simp [guardOK, del, e] at valid
        simp [gone] at bound
        simp [valid, bound]
      · rw [ite_eq_right erased, Nat.zero_add]
        cases e : db k with
        | some _ => split at bound <;> simp <;> omega
        | none =>
          have h : db' k = none := by
            rw [(committed ok).2.2.2.2.2, remains_absent e (fresh a (by simp))]
          rw [h] at bound
          exact bound

end Flint.Apply
