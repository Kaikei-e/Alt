-- NULL means the save time was never recorded; readers then use created_at, which is never earlier.
ALTER TABLE rag_document_versions
    ADD COLUMN IF NOT EXISTS text_saved_at TIMESTAMPTZ;
