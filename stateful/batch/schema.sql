DROP TABLE IF EXISTS batch_attempts, batch_request_waiters, batch_pool_scope_cursors, batch_pool_generations, batch_items, batch_jobs, hllm_batch_schema_version CASCADE;
DROP SEQUENCE IF EXISTS batch_jobs_enqueue_sequence_seq CASCADE;

CREATE TABLE hllm_batch_schema_version (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  version integer NOT NULL CHECK (version = 2)
);

CREATE TABLE batch_jobs (
  api_key_hash text NOT NULL CHECK (api_key_hash ~ '^[0-9a-f]{64}$'),
  id uuid NOT NULL,
  idempotency_hash text NOT NULL,
  input_digest text NOT NULL,
  item_count integer NOT NULL CHECK (item_count BETWEEN 1 AND 1000),
  workflow_id text NOT NULL,
  created_at timestamptz NOT NULL,
  deadline timestamptz NOT NULL,
  last_heartbeat timestamptz,
  last_progress timestamptz,
  waiting_reason text NOT NULL DEFAULT '',
  next_attempt_at timestamptz,
  PRIMARY KEY (api_key_hash, id),
  UNIQUE (api_key_hash, idempotency_hash)
);

CREATE TABLE batch_items (
  api_key_hash text NOT NULL,
  job_id uuid NOT NULL,
  item_index integer NOT NULL CHECK (item_index BETWEEN 0 AND 999),
  custom_id text NOT NULL CHECK (length(custom_id) BETWEEN 1 AND 128),
  request jsonb NOT NULL CHECK (jsonb_typeof(request) = 'object'),
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'active', 'waiting', 'succeeded', 'failed')),
  attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  claim_id uuid,
  dispatched_at timestamptz,
  artifact_id text NOT NULL DEFAULT '',
  queued_at timestamptz NOT NULL DEFAULT now(),
  outcome jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(outcome) = 'object' AND octet_length(outcome::text) <= 65536),
  PRIMARY KEY (api_key_hash, job_id, item_index),
  UNIQUE (api_key_hash, job_id, custom_id),
  FOREIGN KEY (api_key_hash, job_id) REFERENCES batch_jobs (api_key_hash, id) ON DELETE CASCADE,
  CHECK ((state <> 'active') OR (claim_id IS NOT NULL AND dispatched_at IS NOT NULL))
);

INSERT INTO hllm_batch_schema_version (singleton, version) VALUES (true, 2);
