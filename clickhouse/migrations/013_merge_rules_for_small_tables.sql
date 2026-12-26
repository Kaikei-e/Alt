-- Stop merges from rewriting megabytes to absorb a few rows
--
-- The merge selector counts a small part as 5 MiB, so a part of a few MB still
-- qualifies as a partner, then trims parts under 1 % of the total off the range.
-- Nearly every insert therefore rewrote the day's part until it reached 4-5 MiB.
-- Now 16 parts merge at once, and a part of 1 MiB is left alone. Metadata only.
-- Sixteen inserts of over 64 KiB do not fit under 1 MiB, so parts of ten minutes merge anyway.
--
-- sli_metrics keeps the defaults: 90 daily partitions, about 0.2 GB of merges a day.
-- Guarded by clickhouse/tests/merge_rewrite_test.sh.

ALTER TABLE logs MODIFY SETTING
    merge_selector_enable_heuristic_to_remove_small_parts_at_right = 0,
    min_parts_to_merge_at_once = 16,
    max_bytes_to_merge_at_max_space_in_pool = 1048576,
    min_age_to_force_merge_seconds = 600;

ALTER TABLE otel_logs MODIFY SETTING
    merge_selector_enable_heuristic_to_remove_small_parts_at_right = 0,
    min_parts_to_merge_at_once = 16,
    max_bytes_to_merge_at_max_space_in_pool = 1048576,
    min_age_to_force_merge_seconds = 600;

ALTER TABLE otel_traces MODIFY SETTING
    merge_selector_enable_heuristic_to_remove_small_parts_at_right = 0,
    min_parts_to_merge_at_once = 16,
    max_bytes_to_merge_at_max_space_in_pool = 1048576,
    min_age_to_force_merge_seconds = 600;
