package batch

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schemaV2 string

type PostgresStore struct {
	Pool          *pgxpool.Pool
	beforeCommit  func(op string) error
	afterCommit   func(op string) error
	readbackFault error
}

// ApplySchema runs the clean-cut v2 DDL whenever hllm_batch_schema_version is
// absent or < 2, and is an idempotent no-op when version = 2.
func ApplySchema(ctx context.Context, p *pgxpool.Pool) error {
	if p == nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := p.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var exists bool
	if err = tx.QueryRow(ctx, "SELECT to_regclass('hllm_batch_schema_version') IS NOT NULL").Scan(&exists); err != nil {
		return err
	}
	if exists {
		var version int
		if err = tx.QueryRow(ctx, "SELECT version FROM hllm_batch_schema_version WHERE singleton").Scan(&version); err != nil {
			return err
		}
		if version == 2 {
			return tx.Commit(ctx)
		}
		if version > 2 {
			return errors.New("batch: incompatible schema version")
		}
	}
	if _, err = tx.Exec(ctx, schemaV2); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) tx(ctx context.Context, op string, fn func(context.Context, pgx.Tx) error) error {
	if s == nil || s.Pool == nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT set_config('statement_timeout','2000ms',true)"); err != nil {
		return err
	}
	if err = fn(ctx, tx); err != nil {
		return err
	}
	if s.beforeCommit != nil {
		if err = s.beforeCommit(op); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if s.afterCommit != nil {
		return s.afterCommit(op)
	}
	return nil
}

func (s *PostgresStore) Create(ctx context.Context, scope, key string, items []Item, duration time.Duration) (ref JobRef, err error) {
	if !validScope(scope) || key == "" || len(items) < 1 || len(items) > MaximumItems || duration <= 0 {
		return ref, errors.New("batch: invalid manifest")
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return ref, err
	}
	digestHex := hex.EncodeToString(sha256Array(raw))
	keyHex := hex.EncodeToString(sha256Array([]byte(key)))
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte(scope+"\x00"+key)).String()
	now := time.Now().UTC()
	ref = JobRef{Scope: scope, JobID: id, Count: len(items), CreatedAt: now, Deadline: now.Add(duration), WorkflowID: "hllm-batch-v3/" + id}
	err = s.tx(ctx, "create", func(ctx context.Context, tx pgx.Tx) error {
		tag, e := tx.Exec(ctx, `INSERT INTO batch_jobs(api_key_hash,id,idempotency_hash,input_digest,item_count,workflow_id,created_at,deadline) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(api_key_hash,idempotency_hash) DO NOTHING`,
			scope, id, keyHex, digestHex, len(items), ref.WorkflowID, now, ref.Deadline)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			var priorDigest string
			e = tx.QueryRow(ctx, `SELECT id::text,input_digest,item_count,workflow_id,created_at,deadline FROM batch_jobs WHERE api_key_hash=$1 AND idempotency_hash=$2`, scope, keyHex).
				Scan(&ref.JobID, &priorDigest, &ref.Count, &ref.WorkflowID, &ref.CreatedAt, &ref.Deadline)
			if e != nil {
				return e
			}
			if priorDigest != digestHex {
				return ErrConflict
			}
			return nil
		}
		rows := make([][]any, len(items))
		for i, item := range items {
			encoded, e := json.Marshal(item.Generation)
			if e != nil {
				return e
			}
			rows[i] = []any{scope, id, i, item.CustomID, encoded}
		}
		_, e = tx.CopyFrom(ctx, pgx.Identifier{"batch_items"}, []string{"api_key_hash", "job_id", "item_index", "custom_id", "request"}, pgx.CopyFromRows(rows))
		return e
	})
	return ref, err
}

func sha256Array(b []byte) []byte { sum := sha256.Sum256(b); return sum[:] }

func (s *PostgresStore) Status(ctx context.Context, scope, id string) (v Status, err error) {
	if !validScope(scope) {
		return v, ErrNotFound
	}
	if _, e := uuid.Parse(id); e != nil {
		return v, ErrNotFound
	}
	err = s.tx(ctx, "status", func(ctx context.Context, tx pgx.Tx) error {
		e := tx.QueryRow(ctx, `SELECT id::text,created_at,deadline,last_heartbeat,last_progress,waiting_reason,next_attempt_at FROM batch_jobs WHERE api_key_hash=$1 AND id=$2`, scope, id).
			Scan(&v.JobID, &v.CreatedAt, &v.Deadline, &v.LastWorkerHeartbeat, &v.LastProgressAt, &v.WaitingReason, &v.NextAttemptAt)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if e != nil {
			return e
		}
		return tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE state='queued'),count(*) FILTER(WHERE state='active'),count(*) FILTER(WHERE state='waiting'),count(*) FILTER(WHERE state='succeeded'),count(*) FILTER(WHERE state='failed') FROM batch_items WHERE api_key_hash=$1 AND job_id=$2`, scope, id).
			Scan(&v.Counts.Total, &v.Counts.Queued, &v.Counts.Active, &v.Counts.Waiting, &v.Counts.Succeeded, &v.Counts.Failed)
	})
	if err != nil {
		return v, err
	}
	v.Status = "queued"
	if v.Counts.Active > 0 || v.Counts.Succeeded+v.Counts.Failed > 0 {
		v.Status = "running"
	}
	if v.WaitingReason != "" && v.Counts.Active == 0 {
		v.Status = "waiting"
	}
	if v.Counts.Done() {
		v.Status, v.WaitingReason, v.NextAttemptAt = "completed", "", nil
		if v.Counts.Failed > 0 {
			v.Status = "completed_with_errors"
		}
	}
	return v, nil
}

func loadRow(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, r Ref) (v StoredItem, err error) {
	var request, outcome []byte
	err = q.QueryRow(ctx, `SELECT i.custom_id,i.request,i.state,i.attempts,COALESCE(i.claim_id::text,''),i.dispatched_at,i.artifact_id,i.outcome,j.created_at,j.deadline,i.queued_at FROM batch_items i JOIN batch_jobs j ON j.api_key_hash=i.api_key_hash AND j.id=i.job_id WHERE i.api_key_hash=$1 AND i.job_id=$2 AND i.item_index=$3`, r.Scope, r.JobID, r.Index).
		Scan(&v.Item.CustomID, &request, &v.State, &v.Attempt, &v.ClaimID, &v.DispatchedAt, &v.ArtifactID, &outcome, &v.CreatedAt, &v.Deadline, &v.ReadyAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, err
	}
	if err = json.Unmarshal(request, &v.Item.Generation); err != nil {
		return v, err
	}
	err = json.Unmarshal(outcome, &v.Outcome)
	return v, err
}

func (s *PostgresStore) Load(ctx context.Context, r Ref) (v StoredItem, err error) {
	err = s.tx(ctx, "load", func(ctx context.Context, tx pgx.Tx) error { var e error; v, e = loadRow(ctx, tx, r); return e })
	return v, err
}

func (s *PostgresStore) ListPending(ctx context.Context, j JobRef) (items []PendingItem, err error) {
	err = s.tx(ctx, "list_pending", func(ctx context.Context, tx pgx.Tx) error {
		rows, e := tx.Query(ctx, `SELECT item_index,state,attempts,COALESCE(claim_id::text,''),dispatched_at FROM batch_items WHERE api_key_hash=$1 AND job_id=$2 AND state NOT IN ('succeeded','failed') ORDER BY item_index`, j.Scope, j.JobID)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var p PendingItem
			if e := rows.Scan(&p.Index, &p.State, &p.Attempt, &p.ClaimID, &p.DispatchedAt); e != nil {
				return e
			}
			items = append(items, p)
		}
		return rows.Err()
	})
	return items, err
}

// MarkDispatched fences at-most-once upstream entry via a single-row CAS and
// recovers ambiguous commit errors through one positive claim_id readback.
func (s *PostgresStore) MarkDispatched(ctx context.Context, r Ref, claimID string) (v StoredItem, err error) {
	if _, e := uuid.Parse(claimID); e != nil {
		return v, errors.New("batch: valid claim_id UUID required")
	}
	err = s.tx(ctx, "mark_dispatched", func(ctx context.Context, tx pgx.Tx) error {
		var attempts int
		var dispatchedAt time.Time
		e := tx.QueryRow(ctx, `UPDATE batch_items SET state='active',attempts=attempts+1,claim_id=$4::uuid,dispatched_at=now() WHERE api_key_hash=$1 AND job_id=$2 AND item_index=$3 AND state IN ('queued','waiting') RETURNING attempts,dispatched_at`,
			r.Scope, r.JobID, r.Index, claimID).Scan(&attempts, &dispatchedAt)
		if errors.Is(e, pgx.ErrNoRows) {
			cur, loadErr := loadRow(ctx, tx, r)
			if loadErr != nil {
				return loadErr
			}
			if cur.State == "succeeded" || cur.State == "failed" {
				v = cur
				return nil
			}
			return ErrConflict
		}
		if e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `UPDATE batch_jobs SET last_heartbeat=now(),last_progress=now(),waiting_reason='',next_attempt_at=NULL WHERE api_key_hash=$1 AND id=$2`, r.Scope, r.JobID); e != nil {
			return e
		}
		v, e = loadRow(ctx, tx, r)
		return e
	})
	if err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) && s != nil && s.Pool != nil {
		if s.readbackFault != nil {
			return StoredItem{}, s.readbackFault
		}
		if confirmed, readErr := loadRow(ctx, s.Pool, r); readErr == nil && confirmed.State == "active" && confirmed.ClaimID == claimID && confirmed.DispatchedAt != nil {
			return confirmed, nil
		}
	}
	return v, err
}

// SettleItem applies an idempotent state transition without mutating terminal rows.
func (s *PostgresStore) SettleItem(ctx context.Context, r Ref, claimID string, o Outcome) (v StoredItem, err error) {
	state := "failed"
	if o.Kind == "completed" {
		state = "succeeded"
	} else if o.Kind == "rejected" {
		state = "waiting"
	}
	raw, e := json.Marshal(o)
	if e != nil {
		return v, e
	}
	err = s.tx(ctx, "settle_item", func(ctx context.Context, tx pgx.Tx) error {
		if state == "waiting" {
			_, e = tx.Exec(ctx, `UPDATE batch_items SET state='waiting',claim_id=NULL,dispatched_at=NULL,queued_at=now(),outcome=$4 WHERE api_key_hash=$1 AND job_id=$2 AND item_index=$3 AND state NOT IN ('succeeded','failed')`, r.Scope, r.JobID, r.Index, raw)
		} else {
			_, e = tx.Exec(ctx, `UPDATE batch_items SET state=$4,artifact_id=CASE WHEN $4='succeeded' THEN $5 ELSE artifact_id END,outcome=$6 WHERE api_key_hash=$1 AND job_id=$2 AND item_index=$3 AND state NOT IN ('succeeded','failed')`, r.Scope, r.JobID, r.Index, state, o.ArtifactID, raw)
		}
		if e != nil {
			return e
		}
		if state == "waiting" && o.RetryAfterMS > 0 {
			next := time.Now().UTC().Add(time.Duration(o.RetryAfterMS) * time.Millisecond)
			_, e = tx.Exec(ctx, `UPDATE batch_jobs SET last_heartbeat=now(),last_progress=now(),waiting_reason='provider_throttled',next_attempt_at=$3 WHERE api_key_hash=$1 AND id=$2`, r.Scope, r.JobID, next)
		} else {
			_, e = tx.Exec(ctx, `UPDATE batch_jobs SET last_heartbeat=now(),last_progress=now() WHERE api_key_hash=$1 AND id=$2`, r.Scope, r.JobID)
		}
		if e != nil {
			return e
		}
		v, e = loadRow(ctx, tx, r)
		return e
	})
	return v, err
}

func (s *PostgresStore) Heartbeat(ctx context.Context, r Ref, progress bool) error {
	return s.tx(ctx, "heartbeat", func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `UPDATE batch_jobs SET last_heartbeat=now(),last_progress=CASE WHEN $3 THEN now() ELSE last_progress END WHERE api_key_hash=$1 AND id=$2`, r.Scope, r.JobID, progress)
		return e
	})
}

func (s *PostgresStore) ExpireJob(ctx context.Context, j JobRef) error {
	raw, _ := json.Marshal(Outcome{Kind: "failed", Error: &ItemError{Code: "job_deadline_exceeded", Message: "The job deadline expired before this item completed."}})
	return s.tx(ctx, "expire_job", func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `UPDATE batch_items SET state='failed',outcome=$3 WHERE api_key_hash=$1 AND job_id=$2 AND state IN ('queued','waiting')`, j.Scope, j.JobID, raw); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `UPDATE batch_jobs SET last_progress=now(),waiting_reason='',next_attempt_at=NULL WHERE api_key_hash=$1 AND id=$2`, j.Scope, j.JobID)
		return e
	})
}
