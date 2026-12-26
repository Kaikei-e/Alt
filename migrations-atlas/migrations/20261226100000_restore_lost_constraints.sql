-- A restore that loaded one dump twice left doubled rows, over which these constraints could not be created (ADR-001147).

-- Stop before anything changes if a row cannot be explained by the double load.
DO $$
DECLARE
    unexpected bigint;
BEGIN
    SELECT count(*) INTO unexpected
    FROM (
        SELECT id FROM declined_domains
        GROUP BY id
        HAVING count(DISTINCT (user_id, domain, created_at)) > 1
    ) d;
    IF unexpected > 0 THEN
        RAISE EXCEPTION 'declined_domains has % ids whose rows differ, so none can be dropped as a copy', unexpected;
    END IF;

    SELECT count(*) INTO unexpected
    FROM article_tags t
    WHERE NOT EXISTS (SELECT 1 FROM articles a WHERE a.id = t.article_id);
    IF unexpected > 0 THEN
        RAISE EXCEPTION 'article_tags has % rows without an article', unexpected;
    END IF;
END $$;

-- A feed insert locks feeds before feed_links, so this does too.
LOCK TABLE feeds, user_feed_subscriptions, feed_link_availability IN SHARE ROW EXCLUSIVE MODE;
LOCK TABLE feed_links IN ACCESS EXCLUSIVE MODE;

-- Of the rows with one url, the one with the most feeds stays, the lowest id on a tie.
CREATE TEMP TABLE feed_link_merge ON COMMIT DROP AS
SELECT id AS drop_id, keep_id
FROM (
    SELECT id, first_value(id) OVER (PARTITION BY url ORDER BY feed_count DESC, id) AS keep_id
    FROM (
        SELECT fl.id, fl.url, (SELECT count(*) FROM feeds f WHERE f.feed_link_id = fl.id) AS feed_count
        FROM feed_links fl
        WHERE fl.url IN (SELECT url FROM feed_links GROUP BY url HAVING count(*) > 1)
    ) counted
) ranked
WHERE id <> keep_id;

UPDATE feeds f
SET feed_link_id = m.keep_id
FROM feed_link_merge m
WHERE f.feed_link_id = m.drop_id;

-- A reader of either row stays subscribed, since the earlier date and with the cap they set.
INSERT INTO user_feed_subscriptions AS kept (user_id, feed_link_id, created_at, daily_cap)
SELECT s.user_id, m.keep_id, min(s.created_at), max(s.daily_cap)
FROM user_feed_subscriptions s
JOIN feed_link_merge m ON m.drop_id = s.feed_link_id
GROUP BY s.user_id, m.keep_id
ON CONFLICT (user_id, feed_link_id) DO UPDATE
SET created_at = LEAST(kept.created_at, EXCLUDED.created_at),
    daily_cap = GREATEST(kept.daily_cap, EXCLUDED.daily_cap);

-- The feed is still collected if either row was. A missing availability row means active.
UPDATE feed_link_availability kept
SET is_active = true, consecutive_failures = 0, last_failure_at = NULL, last_failure_reason = NULL
FROM feed_link_merge m
LEFT JOIN feed_link_availability dropped ON dropped.feed_link_id = m.drop_id
WHERE kept.feed_link_id = m.keep_id
  AND NOT kept.is_active
  AND COALESCE(dropped.is_active, true);

DELETE FROM feed_links fl USING feed_link_merge m WHERE fl.id = m.drop_id;

DELETE FROM declined_domains a USING declined_domains b WHERE a.id = b.id AND a.ctid > b.ctid;

-- The names are the ones the earlier migrations gave.
CREATE UNIQUE INDEX IF NOT EXISTS idx_article_summaries_unique_article ON article_summaries (article_id);

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'feed_links'::regclass AND conname = 'feed_links_url_key') THEN
        ALTER TABLE feed_links ADD CONSTRAINT feed_links_url_key UNIQUE (url);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'declined_domains'::regclass AND conname = 'declined_domains_pkey') THEN
        ALTER TABLE declined_domains ADD CONSTRAINT declined_domains_pkey PRIMARY KEY (id);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'article_summaries'::regclass AND conname = 'article_summaries_pkey') THEN
        ALTER TABLE article_summaries ADD CONSTRAINT article_summaries_pkey PRIMARY KEY (id);
    END IF;
    -- NOT VALID checks new rows only. The next migration checks the old ones without blocking writes.
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'article_tags'::regclass AND conname = 'article_tags_article_id_fkey') THEN
        ALTER TABLE article_tags ADD CONSTRAINT article_tags_article_id_fkey
            FOREIGN KEY (article_id) REFERENCES articles (id) ON DELETE CASCADE NOT VALID;
    END IF;
END $$;
