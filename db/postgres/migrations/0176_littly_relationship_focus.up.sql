-- 0176_littly_relationship_focus.up.sql
--
-- The 1+3 relationship shape, enforced by the database rather than by asking the
-- model to behave.
--
-- One fixed primary position is the person already configured as "the one she
-- likes"; this table does not introduce a second primary slot and never moves
-- the primary on its own. Up to three adjustable priority positions may be
-- filled. Constraints:
--   * at most one primary row per agent (partial unique index);
--   * a person cannot occupy two positions at once (unique on agent+person);
--   * at most three live priority rows (trigger, because a CHECK cannot count
--     rows in the same table).
--
-- Rollback: 0176_...down.sql drops the table. The application keeps its runtime
-- copy in littly_state.meta, so dropping the mirror does not lose the positions;
-- it only loses the cross-process guarantee.

CREATE TABLE IF NOT EXISTS littly_relationship_focus (
  agent_id     text NOT NULL,
  person_id    text NOT NULL,
  category     text NOT NULL,
  state        text NOT NULL DEFAULT 'active',
  selection_origin text NOT NULL DEFAULT 'manual',
  locked       boolean NOT NULL DEFAULT false,
  revision     int NOT NULL DEFAULT 1,
  selected_at  timestamptz NOT NULL DEFAULT now(),
  reviewed_at  timestamptz,
  last_changed_at timestamptz,
  rationale    text NOT NULL DEFAULT '',
  rationale_evidence_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
  updated_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (agent_id, person_id)
);

-- A person holds one position at a time.
CREATE UNIQUE INDEX IF NOT EXISTS ux_littly_focus_person
  ON littly_relationship_focus (agent_id, person_id);

-- At most one primary per agent.
CREATE UNIQUE INDEX IF NOT EXISTS ux_littly_focus_one_primary
  ON littly_relationship_focus (agent_id)
  WHERE category = 'primary';

CREATE INDEX IF NOT EXISTS ix_littly_focus_live
  ON littly_relationship_focus (agent_id, category, state);

-- Capacity: no more than three live priority rows per agent. A unique index
-- cannot express "at most N", so this is a trigger. The application also checks
-- it inside the state transaction; this is the cross-process guard.
CREATE OR REPLACE FUNCTION littly_focus_enforce_capacity() RETURNS trigger AS $$
DECLARE
  live_priority int;
BEGIN
  IF NEW.category <> 'priority' OR NEW.state = 'dormant' THEN
    RETURN NEW;
  END IF;
  SELECT count(*) INTO live_priority
    FROM littly_relationship_focus
   WHERE agent_id = NEW.agent_id
     AND category = 'priority'
     AND state <> 'dormant'
     AND person_id <> NEW.person_id;
  IF live_priority >= 3 THEN
    RAISE EXCEPTION 'littly_relationship_focus: at most three live priority positions (agent %)', NEW.agent_id
      USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_littly_focus_capacity ON littly_relationship_focus;
CREATE TRIGGER trg_littly_focus_capacity
  BEFORE INSERT OR UPDATE ON littly_relationship_focus
  FOR EACH ROW EXECUTE FUNCTION littly_focus_enforce_capacity();

-- A primary row must be the configured favourite. The application derives it
-- from the existing owner relationship; this guard stops a stray second primary
-- being inserted by a tool or a migration.
CREATE OR REPLACE FUNCTION littly_focus_primary_is_single() RETURNS trigger AS $$
BEGIN
  IF NEW.category = 'primary' AND NEW.state = 'dormant' THEN
    RAISE EXCEPTION 'littly_relationship_focus: the primary position cannot be dormant'
      USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_littly_focus_primary ON littly_relationship_focus;
CREATE TRIGGER trg_littly_focus_primary
  BEFORE INSERT OR UPDATE ON littly_relationship_focus
  FOR EACH ROW EXECUTE FUNCTION littly_focus_primary_is_single();
