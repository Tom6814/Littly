-- 0175_littly_source_archive.down.sql
--
-- Rollback for Stage A.
--
-- SAFETY: read this before running it.
--
-- The archive tables hold every conversation written after the upgrade. The
-- inline messages inside `littly_state.data` were intentionally left in place,
-- so dropping these tables does not lose the pre-upgrade history — but it DOES
-- lose everything said after the migration, because those turns were only ever
-- written to the archive.
--
-- To keep the post-upgrade conversation, export it first:
--   SELECT jsonb_agg(to_jsonb(e) ORDER BY e.seq) FROM littly_source_events e;
-- and keep the result. There is no automatic re-import back into the JSONB blob.
--
-- The memory lifecycle columns are removed last: they mirror fields the JSONB
-- blob also carries, so the application keeps working without them.

DROP INDEX IF EXISTS ix_littly_memories_status;
DROP INDEX IF EXISTS ix_littly_memories_people_ids;
ALTER TABLE littly_memories DROP COLUMN IF EXISTS people_ids;
ALTER TABLE littly_memories DROP COLUMN IF EXISTS event_time_known;
ALTER TABLE littly_memories DROP COLUMN IF EXISTS time_precision;
ALTER TABLE littly_memories DROP COLUMN IF EXISTS valid_until;
ALTER TABLE littly_memories DROP COLUMN IF EXISTS valid_from;
ALTER TABLE littly_memories DROP COLUMN IF EXISTS target_time;

DROP INDEX IF EXISTS ix_littly_conversation_turns_status;
DROP INDEX IF EXISTS ix_littly_conversation_turns_request;
DROP INDEX IF EXISTS ix_littly_conversation_turns_conversation;
DROP TABLE IF EXISTS littly_conversation_turns;

DROP INDEX IF EXISTS ix_littly_source_events_turn;
DROP INDEX IF EXISTS ix_littly_source_events_participants;
DROP INDEX IF EXISTS ix_littly_source_events_peer;
DROP INDEX IF EXISTS ix_littly_source_events_actor;
DROP INDEX IF EXISTS ix_littly_source_events_recent;
DROP INDEX IF EXISTS ix_littly_source_events_conversation;
DROP TABLE IF EXISTS littly_source_events;
