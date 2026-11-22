-- 0176_littly_relationship_focus.down.sql
--
-- SAFETY: the runtime copy of the positions lives in littly_state.meta under the
-- key "relationship_focus". Dropping the mirror table loses the cross-process
-- capacity/uniqueness guarantee, not the positions themselves. To keep a copy of
-- the mirror first:
--   SELECT jsonb_agg(to_jsonb(f)) FROM littly_relationship_focus f;
--
-- The primary position is derived from the existing favourite-person
-- configuration, so it reappears after a rollback without a data step.

DROP TRIGGER IF EXISTS trg_littly_focus_primary ON littly_relationship_focus;
DROP TRIGGER IF EXISTS trg_littly_focus_capacity ON littly_relationship_focus;
DROP FUNCTION IF EXISTS littly_focus_primary_is_single();
DROP FUNCTION IF EXISTS littly_focus_enforce_capacity();
DROP TABLE IF EXISTS littly_relationship_focus;
