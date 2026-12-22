import Flint.Command
open Flint.Command Flint.CommandAdmission

-- First Apply, repeated Push, rollback and an invalid authority observation.
def main : IO Unit := do
  let key : Intent := ⟨1, 2, 3, 4⟩
  let job : Job := ⟨key, 10, []⟩
  for now in [0, 9, 10, 11] do
    for live in [false, true] do
      for a in [0, 1, 32, 33, 65567, 65568] do
        for p in [0, 1] do
          let admitted := validAttempt 65535 32 a && p == 0
          let xs := if admitted then [Event.execute key now live, Event.finish] else []
          let st := run job xs
          let ack := decide (respond st p = Reply.ack)
          let again := run job (xs ++ [.lostReply, .restart] ++ xs)
          let rejected := decide (st.phase = Phase.rejected)
          IO.println s!"push {now} {live} {a} {p} {st.applications} {rejected} {ack} {decide (respond again p = Reply.ack)}"
  for ns in [1, 999, 1000, 1001, 1000900000, 1000900001, 9223372036854775807] do
    for name in ["account", "case", "session", "recovery-window", "receipt", "rate", "grant",
      "link", "token", "spent", "assertion", "flow", "external-flow", "challenge", "code",
      "proof", "audit", "end", "ended", "family", "refresh", "reserved", "operation", "purge", "mail"] do
      let k := if name == "operation" then Retention.operation true
        else if ["reserved", "purge", "mail"].contains name then .protectedRecord else .disposable
      IO.println s!"ttl {name} {ns} {(ttl k (some ns)).getD 0}"
  -- Same sealed bytes, confirmed absence and the Server's three-second RPC.
  for first in [1, 500, 2147483647, 4294967295] do
    for now in [0, first-1, first, first+1, first+604796, first+604797, first+604798, first+604800] do
      let allowed := decide (advice first now 3 true .absent = .resend)
      IO.println s!"resend {first} {now} {allowed}"
