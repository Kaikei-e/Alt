------------------------------ MODULE IndexUpsert ------------------------------
EXTENDS ArticleOutboxRag, TLC

EmitUpsert ==
  UpsertSucceeds => PrintT("UPSERT|" \o ToString(indexed) \o "|" \o ToString(text[Head(batch)])
                                     \o "|" \o ToString(indexed'))
===============================================================================
