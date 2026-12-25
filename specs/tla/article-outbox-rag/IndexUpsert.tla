------------------------------ MODULE IndexUpsert ------------------------------
EXTENDS ArticleOutboxRag, TLC

VARIABLE told  \* what is held and what arrives, before UpsertIndex runs

\* Saves 1..6 pair two texts with three times, so that each meets every other
TwoTexts(n) == ((n - 1) % 2) + 1
ThreeTimes(i) == (text[i] + 1) \div 2

Show(n, at) == ToString(IF n = 0 THEN 0 ELSE Content(n)) \o "@" \o ToString(at)

UpsertInit ==
  /\ \E held \in 0..Saves : indexed = held /\ indexedAt = (IF held = 0 THEN 0 ELSE (held + 1) \div 2)
  /\ \E n \in Rows : text = [i \in Rows |-> IF i = 1 THEN n ELSE 0]
  /\ row = [i \in Rows |-> IF i = 1 THEN "PROCESSING" ELSE "unsaved"]
  /\ batch = <<1>> /\ step = "upsert" /\ cancelled = FALSE /\ leaseOver = {}
  /\ attempts = [i \in Rows |-> 0] /\ ragDone = {} /\ running = {}
  /\ delivered = {} /\ appended = {} /\ faults = 0
  /\ told = Show(indexed, indexedAt) \o "|" \o Show(text[1], SavedAt(1))

UpsertNext == UpsertSucceeds /\ UNCHANGED told

EmitUpsert == delivered = {1} => PrintT("UPSERT|" \o told \o "|" \o Show(indexed, indexedAt))
===============================================================================
