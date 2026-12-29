ALTER TABLE scraping_domains
    ADD COLUMN IF NOT EXISTS ai_use text NOT NULL DEFAULT 'follow_site'
        CHECK (ai_use IN ('follow_site', 'on_request', 'off'));

COMMENT ON COLUMN scraping_domains.ai_use IS 'Operator policy for AI use: follow_site, on_request, or off';
