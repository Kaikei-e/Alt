--------------------------- MODULE ArticleOutboxRag ---------------------------
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS
  Saves,           \* how many times one article is saved, each time with another text
  MaxAttempts,     \* maxOutboxUpsertAttempts in outbox_retry_tracker.go, where it is 24
  MaxFaults,       \* kills, timeouts, lost status writes and requeues in one run, in total
  MayHappen        \* which kinds of trouble a run may contain, a subset of Trouble

Trouble == {"saves overlap", "upsert fails", "upsert rejected", "append fails",
            "job timeout", "status write lost", "harvester killed", "FAILED requeued"}
ASSUME MayHappen \subseteq Trouble

Rows == 1..Saves   \* outbox_events rows in created_at order, which is BEGIN order

VARIABLES
  row,        \* outbox_events.status, plus "unsaved" and "open" before the commit
  text,       \* text[i] = n: row i carries the n-th text committed to articles.content
  leaseOver,  \* PROCESSING rows whose next_attempt_at has passed
  batch,      \* rows this tick claimed and has not finished, in claim order
  step,       \* what processOutboxEvents does next for Head(batch)
  cancelled,  \* the job context is done
  attempts,   \* outboxRetryTracker.attempts
  ragDone,    \* outboxRetryTracker.ragUpserted
  indexed,    \* which text the current version in rag-orchestrator holds, 0 for none
  delivered,  \* rows whose UpsertIndex was carried out
  appended,   \* rows whose ArticleCreated is stored
  faults

vars == <<row, text, leaseOver, batch, step, cancelled, attempts, ragDone,
          indexed, delivered, appended, faults>>
saveVars == <<text>>
trackerVars == <<attempts, ragDone>>
effectVars == <<indexed, delivered, appended>>

Steps == {"idle", "next", "upsert", "append", "ack", "release", "fail",
          "releaseThenAppend", "failThenAppend", "appendAfterFailure"}

Committed == {i \in Rows : row[i] \notin {"unsaved", "open"}}
Newest == Cardinality(Committed)
Terminal == {"PROCESSED", "FAILED"}

-------------------------------------------------------------------------------
\* Operators a variant replaces

\* index_article_usecase.go Upsert: takes any text whose hash differs from the current one
IndexAfter(t) == t

\* save_outbox_event_driver.go claimOutboxBatchQuery: WHERE
Claimable(i) == row[i] = "PENDING" \/ (row[i] = "PROCESSING" /\ i \in leaseOver)

\* save_outbox_event_driver.go claimOutboxBatchQuery: ORDER BY created_at ASC
ClaimOrder == [i \in Rows |-> i]

\* outbox_worker.go processOutboxEvents: AppendKnowledgeEvent comes before MarkProcessed
StepAfterUpsert == "append"

\* outbox_worker.go OutboxWorkerJob: one tracker for the life of the process
AttemptsAtClaim == attempts

\* outbox_retry_tracker.go markRagUpserted
RememberUpsert(i) == ragDone \cup {i}

-------------------------------------------------------------------------------
Init ==
  /\ row = [i \in Rows |-> "unsaved"]
  /\ text = [i \in Rows |-> 0]
  /\ leaseOver = {}
  /\ batch = <<>>
  /\ step = "idle"
  /\ cancelled = FALSE
  /\ attempts = [i \in Rows |-> 0]
  /\ ragDone = {}
  /\ indexed = 0
  /\ delivered = {}
  /\ appended = {}
  /\ faults = 0

\* save_article_driver.go SaveArticleForUser: Begin fixes created_at
SaveBegins(i) ==
  /\ row[i] = "unsaved"
  /\ \A j \in Rows : j < i => row[j] /= "unsaved"
  /\ "saves overlap" \in MayHappen \/ \A j \in Rows : row[j] /= "open"
  /\ row' = [row EXCEPT ![i] = "open"]
  /\ UNCHANGED <<text, leaseOver, batch, step, cancelled, trackerVars, effectVars, faults>>

\* save_article_driver.go SaveArticleForUser: Commit stores the text and the row together
SaveCommits(i) ==
  /\ row[i] = "open"
  /\ row' = [row EXCEPT ![i] = "PENDING"]
  /\ text' = [text EXCEPT ![i] = Newest + 1]
  /\ UNCHANGED <<leaseOver, batch, step, cancelled, trackerVars, effectVars, faults>>

Due == SelectSeq(ClaimOrder, Claimable)

\* save_outbox_event_driver.go FetchAndLockPendingOutboxEvents: one transaction, LIMIT 10
ClaimBatch ==
  /\ step = "idle"
  /\ \E n \in 1..Len(Due) :
       LET taken == {Due[k] : k \in 1..n} IN
       /\ batch' = SubSeq(Due, 1, n)
       /\ row' = [i \in Rows |-> IF i \in taken THEN "PROCESSING" ELSE row[i]]
       /\ leaseOver' = leaseOver \ taken
  /\ step' = "next"
  /\ cancelled' = FALSE
  /\ attempts' = AttemptsAtClaim
  /\ UNCHANGED <<text, ragDone, effectVars, faults>>

\* outbox_worker.go processOutboxEvents: len(events) == 0
EmptyTick == step = "idle" /\ Due = <<>> /\ UNCHANGED vars

GoTo(s) == step' = s /\ UNCHANGED batch
FinishEvent ==
  /\ batch' = Tail(batch)
  /\ step' = IF Len(batch) = 1 THEN "idle" ELSE "next"

Forget(i) == attempts' = [attempts EXCEPT ![i] = 0] /\ ragDone' = ragDone \ {i}

\* outbox_worker.go processOutboxEvents: top of the loop
StartEvent ==
  /\ step = "next" /\ ~cancelled
  /\ GoTo(IF Head(batch) \in ragDone THEN "append" ELSE "upsert")
  /\ UNCHANGED <<row, saveVars, leaseOver, cancelled, trackerVars, effectVars, faults>>

RagStores(i) ==
  /\ indexed' = IndexAfter(text[i])
  /\ delivered' = delivered \cup {i}
  /\ UNCHANGED appended

UpsertSucceeds ==
  /\ step = "upsert" /\ ~cancelled
  /\ LET i == Head(batch) IN
     /\ RagStores(i)
     /\ ragDone' = RememberUpsert(i)
     /\ attempts' = [attempts EXCEPT ![i] = 0]
  /\ GoTo(StepAfterUpsert)
  /\ UNCHANGED <<row, saveVars, leaseOver, cancelled, faults>>

\* outbox_worker.go handleUpsertFailure / handleArticleCreatedFailure
CountFailure(i, retry, giveUp) ==
  IF attempts[i] + 1 < MaxAttempts
  THEN /\ attempts' = [attempts EXCEPT ![i] = @ + 1]
       /\ UNCHANGED ragDone
       /\ GoTo(retry)
  ELSE Forget(i) /\ GoTo(giveUp)

\* augur_adapter.go UpsertArticle: transport error or 5xx, nothing stored
UpsertFails ==
  /\ step = "upsert" /\ ("upsert fails" \in MayHappen \/ cancelled)
  /\ CountFailure(Head(batch), "releaseThenAppend", "failThenAppend")
  /\ UNCHANGED <<row, saveVars, leaseOver, cancelled, effectVars, faults>>

\* augur_adapter.go UpsertArticle: rag-orchestrator committed, the reply was lost
UpsertReplyLost ==
  /\ step = "upsert" /\ ("upsert fails" \in MayHappen \/ cancelled)
  /\ RagStores(Head(batch))
  /\ CountFailure(Head(batch), "releaseThenAppend", "failThenAppend")
  /\ UNCHANGED <<row, saveVars, leaseOver, cancelled, faults>>

\* augur_adapter.go UpsertArticle: 4xx, never retried
UpsertRejected ==
  /\ step = "upsert" /\ "upsert rejected" \in MayHappen /\ ~cancelled
  /\ Forget(Head(batch))
  /\ GoTo("failThenAppend")
  /\ UNCHANGED <<row, saveVars, leaseOver, cancelled, effectVars, faults>>

AppendSucceeds ==
  /\ step \in {"append", "appendAfterFailure"} /\ ~cancelled
  /\ appended' = appended \cup {Head(batch)}
  /\ IF step = "append"
     THEN Forget(Head(batch)) /\ GoTo("ack")
     ELSE FinishEvent /\ UNCHANGED trackerVars
  /\ UNCHANGED <<row, saveVars, leaseOver, cancelled, indexed, delivered, faults>>

AppendFails ==
  /\ step \in {"append", "appendAfterFailure"} /\ ("append fails" \in MayHappen \/ cancelled)
  /\ IF step = "append"
     THEN CountFailure(Head(batch), "release", "fail")
     ELSE FinishEvent /\ UNCHANGED trackerVars
  /\ UNCHANGED <<row, saveVars, leaseOver, cancelled, effectVars, faults>>

AfterStatusWrite ==
  IF step \in {"releaseThenAppend", "failThenAppend"}
  THEN GoTo("appendAfterFailure")
  ELSE FinishEvent

StatusWritten ==
  CASE step = "ack" -> "PROCESSED"
    [] step \in {"fail", "failThenAppend"} -> "FAILED"
    [] OTHER -> "PENDING"

WritesStatus ==
  \/ step \in {"ack", "release", "fail", "releaseThenAppend", "failThenAppend"}
  \/ step = "next" /\ cancelled

Strikes(kind) == kind \in MayHappen /\ faults < MaxFaults /\ faults' = faults + 1

\* save_outbox_event_driver.go UpdateOutboxEventStatus; also resetClaimedEventsToPending
WriteStatus ==
  /\ WritesStatus
  /\ row' = [row EXCEPT ![Head(batch)] = StatusWritten]
  /\ AfterStatusWrite
  /\ UNCHANGED <<saveVars, leaseOver, cancelled, trackerVars, effectVars, faults>>

\* outbox_worker.go markProcessed / releaseForRetry: the error is logged and the worker goes on
StatusWriteLost ==
  /\ WritesStatus
  /\ Strikes("status write lost")
  /\ AfterStatusWrite
  /\ UNCHANGED <<row, saveVars, leaseOver, cancelled, trackerVars, effectVars>>

\* registry.go outbox-worker Timeout
JobTimesOut ==
  /\ step /= "idle" /\ ~cancelled
  /\ Strikes("job timeout")
  /\ cancelled' = TRUE
  /\ UNCHANGED <<row, saveVars, leaseOver, batch, step, trackerVars, effectVars>>

\* outbox_retry_tracker.go: the counts live in process memory only
HarvesterKilled ==
  /\ Strikes("harvester killed")
  /\ batch' = <<>> /\ step' = "idle" /\ cancelled' = FALSE
  /\ attempts' = [i \in Rows |-> 0] /\ ragDone' = {}
  /\ UNCHANGED <<row, saveVars, leaseOver, effectVars>>

\* outbox_retry_tracker.go: "Recovering that case is an operational decision (re-queue the FAILED rows)"
FailedRowRequeued(i) ==
  /\ row[i] = "FAILED"
  /\ Strikes("FAILED requeued")
  /\ row' = [row EXCEPT ![i] = "PENDING"]
  /\ UNCHANGED <<saveVars, leaseOver, batch, step, cancelled, trackerVars, effectVars>>

\* save_outbox_event_driver.go outboxClaimLease outlasts a tick, so no claimed row is stolen
LeaseRunsOut(i) ==
  /\ step = "idle" /\ row[i] = "PROCESSING" /\ i \notin leaseOver
  /\ leaseOver' = leaseOver \cup {i}
  /\ UNCHANGED <<row, saveVars, batch, step, cancelled, trackerVars, effectVars, faults>>

WorkerStep ==
  \/ ClaimBatch \/ StartEvent \/ WriteStatus
  \/ UpsertSucceeds \/ UpsertFails \/ UpsertReplyLost \/ UpsertRejected
  \/ AppendSucceeds \/ AppendFails

Next ==
  \/ \E i \in Rows : SaveBegins(i) \/ SaveCommits(i) \/ LeaseRunsOut(i) \/ FailedRowRequeued(i)
  \/ WorkerStep
  \/ EmptyTick \/ StatusWriteLost \/ JobTimesOut \/ HarvesterKilled

Spec == Init /\ [][Next]_vars /\ WF_vars(WorkerStep)
             /\ \A i \in Rows : WF_vars(LeaseRunsOut(i))

-------------------------------------------------------------------------------
TypeOK ==
  /\ row \in [Rows -> {"unsaved", "open", "PENDING", "PROCESSING"} \cup Terminal]
  /\ text \in [Rows -> 0..Saves]
  /\ leaseOver \subseteq {i \in Rows : row[i] = "PROCESSING"}
  /\ step \in Steps /\ (step = "idle" <=> batch = <<>>)
  /\ \A k \in 2..Len(batch) : row[batch[k]] = "PROCESSING"
  /\ attempts \in [Rows -> 0..MaxAttempts]
  /\ ragDone \subseteq Rows /\ delivered \subseteq Rows /\ appended \subseteq Rows
  /\ indexed \in 0..Saves /\ faults \in 0..MaxFaults /\ cancelled \in BOOLEAN

AtRest == \A i \in Rows : row[i] \in {"unsaved"} \cup Terminal

\* Once the outbox is drained, Ask Augur searches the text of the newest save.
NewestTextWins ==
  \A i \in Rows :
    (AtRest /\ row[i] = "PROCESSED" /\ text[i] = Newest) => indexed = Newest

\* A PROCESSED row means its text reached rag-orchestrator and its ArticleCreated is stored.
ProcessedMeansDelivered ==
  \A i \in Rows : row[i] = "PROCESSED" => i \in delivered /\ i \in appended

\* Every queued save ends as PROCESSED or FAILED; none is stuck or retried for ever.
EventuallySettled ==
  \A i \in Rows : row[i] = "PENDING" ~> row[i] \in Terminal
===============================================================================
