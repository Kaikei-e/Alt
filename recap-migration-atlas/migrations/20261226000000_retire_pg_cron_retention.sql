-- recap-worker is the only owner of recap-db retention. It keeps the newest runs of each kind,
-- deletes in batches and reports what it deleted. The daily pg_cron job never succeeded.
-- This migration deletes no run.

SELECT cron.unschedule(jobid) FROM cron.job WHERE jobname = 'recap-data-cleanup';

DROP PROCEDURE cleanup_old_recap_data();

-- destructive-ok: recap_retention_config holds one setting row for the procedure dropped above; nothing else reads it.
DROP TABLE recap_retention_config;

-- A card can continue a card of a run that retention has removed. The id stays as a plain value,
-- as in recap_cards.merged_from and recap_card_snapshots.previous_job_id.
ALTER TABLE recap_cards DROP CONSTRAINT recap_cards_continues_card_id_fkey;
