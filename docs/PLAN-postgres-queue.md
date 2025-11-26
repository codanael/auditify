# Plan: Remove Valkey and Use PostgreSQL-Based Job Queue

## Current Architecture

The current system uses Valkey (Redis-compatible) for job queue management:
- `QueuePending` - List of pending job IDs
- `QueueProcessing` - List of jobs being processed
- Job data stored with TTL in separate keys
- Blocking dequeue with `BRPOPLPUSH`
- Similar structure for import jobs

## Proposed Architecture

Replace Valkey with a PostgreSQL-based queue using the existing `analysis_jobs` table with additional fields.

### Database Schema Changes

Add queue-related columns to `analysis_jobs`:

```sql
-- Migration: 003_postgres_queue.sql
ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS
    queued_at TIMESTAMPTZ;

ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS
    started_at TIMESTAMPTZ;

ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS
    worker_id TEXT;  -- Identifies which worker claimed the job

ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS
    attempts INTEGER DEFAULT 0;

ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS
    max_attempts INTEGER DEFAULT 3;

-- Index for efficient queue operations
CREATE INDEX IF NOT EXISTS idx_analysis_jobs_queue
    ON analysis_jobs(status, queued_at)
    WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS idx_analysis_jobs_processing
    ON analysis_jobs(status, started_at, worker_id)
    WHERE status = 'processing';
```

For import jobs, the existing `enf_import_jobs` table already has the necessary structure.

### Queue Implementation

#### Enqueue Operation
```go
func (q *PostgresQueue) Enqueue(ctx context.Context, jobID uuid.UUID) error {
    _, err := q.db.Exec(ctx, `
        UPDATE analysis_jobs
        SET status = 'pending', queued_at = NOW()
        WHERE id = $1
    `, jobID)
    return err
}
```

#### Dequeue Operation (with row locking)
```go
func (q *PostgresQueue) Dequeue(ctx context.Context, workerID string) (*JobMessage, error) {
    // Use SELECT FOR UPDATE SKIP LOCKED for concurrent-safe dequeue
    row := q.db.QueryRow(ctx, `
        UPDATE analysis_jobs
        SET status = 'processing',
            started_at = NOW(),
            worker_id = $1,
            attempts = attempts + 1
        WHERE id = (
            SELECT id FROM analysis_jobs
            WHERE status = 'pending'
            ORDER BY queued_at
            FOR UPDATE SKIP LOCKED
            LIMIT 1
        )
        RETURNING id, file_path, grid_region, country_hint, date_hint
    `, workerID)

    var job JobMessage
    err := row.Scan(&job.ID, &job.FilePath, &job.Region, &job.Country, &job.DateHint)
    if err == pgx.ErrNoRows {
        return nil, nil // No job available
    }
    return &job, err
}
```

#### Blocking Dequeue (Polling-based)
Since PostgreSQL doesn't have native blocking operations like Redis BRPOPLPUSH, we implement polling with notification:

```go
func (q *PostgresQueue) DequeueBlocking(ctx context.Context, workerID string, timeout time.Duration) (*JobMessage, error) {
    deadline := time.Now().Add(timeout)

    // Use LISTEN/NOTIFY for efficient waiting
    conn, _ := q.pool.Acquire(ctx)
    defer conn.Release()

    conn.Exec(ctx, "LISTEN job_queue")
    defer conn.Exec(ctx, "UNLISTEN job_queue")

    for time.Now().Before(deadline) {
        // Try to get a job
        job, err := q.Dequeue(ctx, workerID)
        if err != nil {
            return nil, err
        }
        if job != nil {
            return job, nil
        }

        // Wait for notification or timeout
        waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
        conn.Conn().WaitForNotification(waitCtx)
        cancel()
    }

    return nil, nil
}
```

On enqueue, notify waiting workers:
```go
func (q *PostgresQueue) Enqueue(ctx context.Context, jobID uuid.UUID) error {
    _, err := q.db.Exec(ctx, `
        UPDATE analysis_jobs
        SET status = 'pending', queued_at = NOW()
        WHERE id = $1;

        NOTIFY job_queue;
    `, jobID)
    return err
}
```

### Stale Job Recovery

```go
func (q *PostgresQueue) RecoverStaleJobs(ctx context.Context, timeout time.Duration) (int, error) {
    result, err := q.db.Exec(ctx, `
        UPDATE analysis_jobs
        SET status = 'pending',
            started_at = NULL,
            worker_id = NULL
        WHERE status = 'processing'
          AND started_at < NOW() - $1::interval
          AND attempts < max_attempts
    `, timeout)
    return int(result.RowsAffected()), err
}
```

## Migration Steps

### Step 1: Create PostgresQueue Implementation
1. Create `internal/jobs/pgqueue.go` with PostgreSQL-based queue
2. Implement same interface as current Queue
3. Add database migration for new columns

### Step 2: Create Queue Interface
```go
type JobQueue interface {
    Enqueue(ctx context.Context, job JobMessage) error
    Dequeue(ctx context.Context, timeout time.Duration) (*JobMessage, error)
    Complete(ctx context.Context, jobID uuid.UUID) error
    Fail(ctx context.Context, jobID uuid.UUID, requeue bool) error
    GetQueueLength(ctx context.Context) (int64, error)
    RecoverStaleJobs(ctx context.Context) (int, error)
    Close() error

    // Import queue operations
    EnqueueImport(ctx context.Context, importID uuid.UUID) error
    DequeueImport(ctx context.Context, timeout time.Duration) (*uuid.UUID, error)
    CompleteImport(ctx context.Context, importID uuid.UUID) error
}
```

### Step 3: Update Workers
1. Update worker to use new queue interface
2. Ensure graceful handling of context cancellation
3. Add worker ID for job tracking

### Step 4: Update Docker Compose
1. Remove Valkey service
2. Remove Valkey environment variables
3. Update health checks

### Step 5: Testing
1. Test enqueue/dequeue operations
2. Test concurrent workers
3. Test stale job recovery
4. Load test with multiple workers

## Benefits

1. **Reduced Infrastructure**: No separate Redis/Valkey service needed
2. **ACID Guarantees**: PostgreSQL transactions ensure data consistency
3. **Simpler Operations**: Single database to backup, monitor, and maintain
4. **Rich Queries**: Can easily query job history, statistics, etc.
5. **No Data Loss**: Jobs stored persistently in database

## Trade-offs

1. **Polling Overhead**: Need polling + LISTEN/NOTIFY vs native blocking
2. **Performance**: Slightly higher latency than Redis for queue operations
3. **Connection Usage**: Workers need to hold connections for LISTEN

## Estimated Complexity

- New migration file: ~30 lines
- New pgqueue.go: ~300 lines
- Worker updates: ~50 lines
- Docker compose changes: ~10 lines removed
- Total: ~4-6 hours implementation

## Files to Modify

1. `internal/database/migrations/003_postgres_queue.sql` (new)
2. `internal/jobs/pgqueue.go` (new)
3. `internal/jobs/queue.go` (interface extraction)
4. `internal/jobs/worker.go` (minor updates)
5. `cmd/api/main.go` (remove Valkey init)
6. `cmd/worker/main.go` (use new queue)
7. `docker-compose.yml` (remove Valkey service)
