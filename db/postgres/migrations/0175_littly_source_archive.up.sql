-- 0175_littly_source_archive.up.sql
--
-- Stage A of the long-life memory design: the raw conversation moves out of the
-- single JSONB state row and into two incremental tables.
--
-- Before this migration the whole runtime State — including every message ever
-- exchanged — was one `littly_state.data` JSONB value rewritten on every turn.
-- Writing one message rewrote the entire history, so write cost grew with the
-- conversation and a crash could lose the newest turn together with everything
-- else held in the same row.
--
-- `littly_source_events` is the append-only record of what was actually said or
-- done. `littly_conversation_turns` is the lifecycle of one exchange: the input
-- was accepted, the answer was produced, the answer was delivered (or not).
-- Generation and delivery are separate facts on purpose.
--
-- Both tables are additive. The old inline messages are migrated into
-- `littly_source_events` by the application on first open, and are left in the
-- JSONB blob until an operator confirms the upgrade, so rollback keeps every
-- message reachable either way.
--
-- Rollback is in the matching .down.sql. Dropping these tables does not touch
-- `littly_state`, so a rollback loses only turns written after the upgrade.

CREATE TABLE IF NOT EXISTS littly_source_events (
  id                  text PRIMARY KEY,
  person_id           text NOT NULL DEFAULT '',
  conversation_id     text NOT NULL DEFAULT '',
  conversation_type   text NOT NULL DEFAULT '',
  channel             text NOT NULL DEFAULT '',
  -- actor_id is who produced the event; peer_id is who the conversation was
  -- with. For the assistant's own reply they differ, which is exactly why one
  -- field cannot serve both.
  actor_id            text NOT NULL DEFAULT '',
  peer_id             text NOT NULL DEFAULT '',
  subject_ids         jsonb NOT NULL DEFAULT '[]'::jsonb,
  participant_ids     jsonb NOT NULL DEFAULT '[]'::jsonb,
  audience_scope      text NOT NULL DEFAULT 'unknown_scope',
  audience_people_ids jsonb NOT NULL DEFAULT '[]'::jsonb,
  role                text NOT NULL DEFAULT '',
  kind                text NOT NULL DEFAULT 'message',
  content             text NOT NULL DEFAULT '',
  payload             jsonb NOT NULL DEFAULT '{}'::jsonb,
  occurred_at         timestamptz NOT NULL,
  recorded_at         timestamptz NOT NULL,
  time_precision      text NOT NULL DEFAULT '',
  source_version      text NOT NULL DEFAULT '',
  lifecycle_status    text NOT NULL DEFAULT 'active',
  turn_id             text NOT NULL DEFAULT '',
  reply_to            text NOT NULL DEFAULT '',
  external_id         text NOT NULL DEFAULT '',
  -- seq is the archive's own write order. Occurrence time can tie, so ordering
  -- by time alone would be non-deterministic.
  seq                 bigserial
);

-- Read one conversation in order.
CREATE INDEX IF NOT EXISTS ix_littly_source_events_conversation
  ON littly_source_events (conversation_id, seq);
-- Read one person's recent events.
CREATE INDEX IF NOT EXISTS ix_littly_source_events_recent
  ON littly_source_events (person_id, seq DESC);
-- Who spoke.
CREATE INDEX IF NOT EXISTS ix_littly_source_events_actor
  ON littly_source_events (actor_id);
-- Who the message was with (the assistant's replies carry the peer, not her id).
CREATE INDEX IF NOT EXISTS ix_littly_source_events_peer
  ON littly_source_events (peer_id);
-- Membership queries: "events involving this person".
CREATE INDEX IF NOT EXISTS ix_littly_source_events_participants
  ON littly_source_events USING gin (participant_ids jsonb_path_ops);
-- The turn an event belongs to.
CREATE INDEX IF NOT EXISTS ix_littly_source_events_turn
  ON littly_source_events (turn_id);

CREATE TABLE IF NOT EXISTS littly_conversation_turns (
  turn_id          text PRIMARY KEY,
  person_id        text NOT NULL DEFAULT '',
  conversation_id  text NOT NULL DEFAULT '',
  actor_id         text NOT NULL DEFAULT '',
  audience_id      text NOT NULL DEFAULT '',
  -- request_event_id ties a turn to the exact message it answers, which is what
  -- makes a retry idempotent: the human message is never written twice.
  request_event_id text NOT NULL DEFAULT '',
  assistant_event_id text NOT NULL DEFAULT '',
  status           text NOT NULL DEFAULT 'processing',
  started_at       timestamptz NOT NULL,
  finished_at      timestamptz,
  retry_of         text NOT NULL DEFAULT '',
  attempt          int NOT NULL DEFAULT 1,
  failure_class    text NOT NULL DEFAULT '',
  failure_message  text NOT NULL DEFAULT '',
  delivery_state   text NOT NULL DEFAULT 'not_attempted',
  delivery_error   text NOT NULL DEFAULT '',
  decision_id      text NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS ix_littly_conversation_turns_conversation
  ON littly_conversation_turns (conversation_id, started_at DESC);
CREATE INDEX IF NOT EXISTS ix_littly_conversation_turns_request
  ON littly_conversation_turns (request_event_id);
-- Finding turns that never finished, to resume or report them.
CREATE INDEX IF NOT EXISTS ix_littly_conversation_turns_status
  ON littly_conversation_turns (status, started_at DESC);

-- Memory lifecycle fields. Before this, a plan's target time, a fact's validity
-- window and an uncertain occurrence time were held only in the JSONB blob, so
-- the normalized mirror could not answer "is this a plan, and for when".
--
-- The provenance columns are re-asserted here because 0174 created
-- littly_memories without them; the application added them at runtime. A
-- database built from migrations alone must end up with the same schema, or the
-- indexes below have nothing to index.
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS known_time      timestamptz;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS source_ids      jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS source_version  text NOT NULL DEFAULT '';
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS version         int NOT NULL DEFAULT 1;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS status          text NOT NULL DEFAULT 'active';
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS superseded_by   text;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS assertion       text NOT NULL DEFAULT 'event';
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS confidence      double precision NOT NULL DEFAULT 0.8;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS uncertainty     text NOT NULL DEFAULT '';
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS derived_from    jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS conflict_with   jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS target_time      timestamptz;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS valid_from       timestamptz;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS valid_until      timestamptz;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS time_precision   text NOT NULL DEFAULT '';
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS event_time_known boolean NOT NULL DEFAULT true;
ALTER TABLE littly_memories ADD COLUMN IF NOT EXISTS people_ids       jsonb NOT NULL DEFAULT '[]'::jsonb;

CREATE INDEX IF NOT EXISTS ix_littly_memories_people_ids
  ON littly_memories USING gin (people_ids jsonb_path_ops);
CREATE INDEX IF NOT EXISTS ix_littly_memories_status
  ON littly_memories (person_id, status);
