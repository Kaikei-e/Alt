ALTER TABLE rag_documents
    ADD COLUMN IF NOT EXISTS ai_material boolean NOT NULL DEFAULT false;

COMMENT ON COLUMN rag_documents.ai_material IS
    'True when the current version URL host is accepted for AI material by alt-data-hub.';
