------------------------------- MODULE Variants -------------------------------
EXTENDS ArticleOutboxRag

\* The third save stores the text of the first one again
FirstTextAgain(n) == IF n = 3 THEN 1 ELSE n

\* save_article_driver.go before updated_at had more than one-second precision: saves 1 and 2 share a second
WholeSeconds(i) == (text[i] + 1) \div 2

\* Broken: updated_at is taken at BEGIN, like created_at
TimeOfBegin(i) == i

\* Broken: Upsert takes whatever arrives, as it once did
TakeAnything(i) == TRUE

\* Broken: the shortcut for an unchanged text leaves the stored time alone
KeepOldTime(i) == indexedAt

\* Broken: claimOutboxBatchQuery reads only PENDING, as it did before the lease existed
OnlyPending(i) == row[i] = "PENDING"

\* Broken: claimOutboxBatchQuery orders by created_at DESC
NewestFirst == [i \in Rows |-> Saves + 1 - i]

\* Broken: MarkProcessed runs before AppendKnowledgeEvent, as it once did
AckBeforeAppend == "ack"

\* Broken: every tick calls newOutboxRetryTracker()
FreshTracker == [i \in Rows |-> 0]

\* Broken: markRagUpserted no longer remembers the row
ForgetUpsert(i) == ragDone

-------------------------------------------------------------------------------
\* Rows that ended as FAILED before rag-orchestrator recorded save times, now waiting for a requeue
OldFailedRows(held, heldAt) ==
  /\ row = [i \in Rows |-> "FAILED"] /\ text = [i \in Rows |-> i]
  /\ leaseOver = {} /\ batch = <<>> /\ step = "idle" /\ cancelled = FALSE
  /\ attempts = [i \in Rows |-> 0] /\ ragDone = {}
  /\ indexed = held /\ indexedAt = heldAt /\ running = {}
  /\ delivered = {} /\ appended = {} /\ faults = 0

\* The held text may be of any save, and was indexed at any moment after it, even after the last save
NoTimeRecorded == \E held \in 1..Saves : \E at \in held..(Saves + 1) : OldFailedRows(held, at)

\* `backfill run` has sent the newest text of the article
AfterBackfill == OldFailedRows(Saves, Saves)

\* Broken: a held text without a save time counts as older than everything
NoTimeMeansOldest == \E held \in 1..Saves : OldFailedRows(held, 0)

SpecNoTimeRecorded == NoTimeRecorded /\ [][Next]_vars
SpecAfterBackfill == AfterBackfill /\ [][Next]_vars
SpecNoTimeMeansOldest == NoTimeMeansOldest /\ [][Next]_vars
===============================================================================
