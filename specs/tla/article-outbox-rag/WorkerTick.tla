------------------------------ MODULE WorkerTick ------------------------------
EXTENDS ArticleOutboxRag, TLC

VARIABLES
  before,  \* the tracker's view of each claimed row when the tick starts
  script   \* every call the worker makes in this tick, with the answer it gets

View(n) ==
  LET Show(i) == ToString(attempts[i]) \o (IF i \in ragDone THEN " upserted" ELSE " new")
      RECURSIVE Upto(_)
      Upto(i) == IF i = 1 THEN Show(1) ELSE Upto(i - 1) \o "," \o Show(i)
  IN Upto(n)

\* outbox_worker.go processOutboxEvents, just after ClaimBatch returned rows 1..n
TickInit ==
  /\ \E n \in Rows :
       /\ batch = [k \in 1..n |-> k]
       /\ row = [i \in Rows |-> IF i <= n THEN "PROCESSING" ELSE "unsaved"]
       /\ text = [i \in Rows |-> IF i <= n THEN i ELSE 0]
       /\ attempts \in [Rows -> 0..(MaxAttempts - 1)]
       /\ ragDone \in SUBSET Rows
       /\ \A i \in Rows : n > 1 \/ i > n => attempts[i] = 0 /\ i \notin ragDone
       /\ before = View(n)
  /\ leaseOver = {} /\ step = "next" /\ cancelled = FALSE
  /\ indexed = 0 /\ indexedAt = 0 /\ running = {}
  /\ delivered = {} /\ appended = {} /\ faults = 0
  /\ script = ""

Call(name, answer) ==
  /\ script' = script \o (IF script = "" THEN "" ELSE ";")
                      \o name \o " " \o ToString(Head(batch)) \o " " \o answer
  /\ UNCHANGED before

TickNext ==
  \/ StartEvent /\ UNCHANGED <<before, script>>
  \/ UpsertSucceeds /\ Call("upsert", "ok")
  \/ UpsertFails /\ Call("upsert", "down")
  \/ UpsertRejected /\ Call("upsert", "rejected")
  \/ AppendSucceeds /\ Call("append", "ok")
  \/ AppendFails /\ Call("append", "down")
  \/ WriteStatus /\ Call("write", StatusWritten)
  \/ StatusWriteLost /\ Call("write", StatusWritten \o " lost")
  \/ JobTimesOut /\ Call("timeout", IF step \in {"upsert", "append"} THEN "during" ELSE "before")

ASSUME PrintT("MODEL|MaxAttempts|" \o ToString(MaxAttempts))

\* The rows of a tick are 1..n, and row n + 1 is still "unsaved"
Claimed == Cardinality(Committed)

EmitTick == step = "idle" => PrintT("TICK|" \o before \o "|" \o script \o "|" \o View(Claimed))
===============================================================================
