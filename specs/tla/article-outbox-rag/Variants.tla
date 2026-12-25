------------------------------- MODULE Variants -------------------------------
EXTENDS ArticleOutboxRag

\* Proposed fix: UpsertIndex compares updated_at and drops the older text
KeepNewerText(t) == IF t < indexed THEN indexed ELSE t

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
===============================================================================
