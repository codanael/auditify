package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresQueue implements job queue operations using PostgreSQL
type PostgresQueue struct {
	pool              *pgxpool.Pool
	workerID          string
	visibilityTimeout time.Duration
}

// PostgresQueueConfig holds configuration for PostgreSQL queue
type PostgresQueueConfig struct {
	WorkerID          string
	VisibilityTimeout time.Duration
}

// NewPostgresQueue creates a new PostgreSQL-based job queue
func NewPostgresQueue(pool *pgxpool.Pool, config PostgresQueueConfig) *PostgresQueue {
	if config.VisibilityTimeout == 0 {
		config.VisibilityTimeout = DefaultVisibilityTimeout
	}
	if config.WorkerID == "" {
		config.WorkerID = uuid.New().String()[:8]
	}
	return &PostgresQueue{
		pool:              pool,
		workerID:          config.WorkerID,
		visibilityTimeout: config.VisibilityTimeout,
	}
}

// Close releases resources (no-op for PostgresQueue since pool is shared)
func (q *PostgresQueue) Close() {
	// Pool is managed externally, don't close it here
}

// Enqueue adds a job to the pending queue
func (q *PostgresQueue) Enqueue(ctx context.Context, job JobMessage) error {
	_, err := q.pool.Exec(ctx, `
		UPDATE analysis_jobs
		SET status = 'pending',
		    queued_at = NOW()
		WHERE id = $1
	`, job.ID)

	if err != nil {
		return fmt.Errorf("failed to enqueue job: %w", err)
	}

	// Notify any listening workers
	q.pool.Exec(ctx, "SELECT pg_notify('job_queue', $1)", job.ID.String())

	return nil
}

// Dequeue retrieves a job from the pending queue (blocking with polling)
func (q *PostgresQueue) Dequeue(ctx context.Context, timeout time.Duration) (*JobMessage, error) {
	if timeout == 0 {
		timeout = DefaultBlockTimeout
	}

	deadline := time.Now().Add(timeout)
	pollInterval := time.Second

	for time.Now().Before(deadline) {
		job, err := q.tryDequeue(ctx)
		if err != nil {
			return nil, err
		}
		if job != nil {
			return job, nil
		}

		// Wait before polling again, but check for context cancellation
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollInterval):
			// Continue polling
		}
	}

	return nil, nil // No job available within timeout
}

// tryDequeue attempts to claim a single job
func (q *PostgresQueue) tryDequeue(ctx context.Context) (*JobMessage, error) {
	var job JobMessage
	var dateHint *time.Time
	var country *string

	// Use SELECT FOR UPDATE SKIP LOCKED for concurrent-safe dequeue
	err := q.pool.QueryRow(ctx, `
		UPDATE analysis_jobs
		SET status = 'processing',
		    started_at = NOW(),
		    worker_id = $1,
		    attempts = COALESCE(attempts, 0) + 1
		WHERE id = (
			SELECT id FROM analysis_jobs
			WHERE status = 'pending'
			ORDER BY queued_at NULLS LAST, created_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING id, file_path, grid_region, country_hint, date_hint
	`, q.workerID).Scan(&job.ID, &job.FilePath, &job.Region, &country, &dateHint)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // No job available
	}
	if err != nil {
		return nil, fmt.Errorf("failed to dequeue job: %w", err)
	}

	if country != nil {
		job.Country = *country
	}
	if dateHint != nil {
		s := dateHint.Format(time.RFC3339)
		job.DateHint = &s
	}

	return &job, nil
}

// Complete marks a job as completed
func (q *PostgresQueue) Complete(ctx context.Context, jobID uuid.UUID) error {
	// Job completion is handled by the database layer (CompleteJob)
	// This method is called by the worker but doesn't need to do anything
	// since the DB update happens in worker.processJob
	return nil
}

// Fail marks a job as failed
func (q *PostgresQueue) Fail(ctx context.Context, jobID uuid.UUID, requeue bool) error {
	if requeue {
		// Check if we haven't exceeded max attempts
		var attempts, maxAttempts int
		err := q.pool.QueryRow(ctx, `
			SELECT COALESCE(attempts, 0), COALESCE(max_attempts, 3)
			FROM analysis_jobs WHERE id = $1
		`, jobID).Scan(&attempts, &maxAttempts)

		if err == nil && attempts < maxAttempts {
			_, err = q.pool.Exec(ctx, `
				UPDATE analysis_jobs
				SET status = 'pending',
				    started_at = NULL,
				    worker_id = NULL,
				    queued_at = NOW()
				WHERE id = $1
			`, jobID)
			return err
		}
	}

	// Don't requeue - job status is already set to failed by worker
	return nil
}

// GetQueueLength returns the number of jobs in the pending queue
func (q *PostgresQueue) GetQueueLength(ctx context.Context) (int64, error) {
	var count int64
	err := q.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM analysis_jobs WHERE status = 'pending'
	`).Scan(&count)
	return count, err
}

// GetProcessingLength returns the number of jobs being processed
func (q *PostgresQueue) GetProcessingLength(ctx context.Context) (int64, error) {
	var count int64
	err := q.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM analysis_jobs WHERE status = 'processing'
	`).Scan(&count)
	return count, err
}

// RecoverStaleJobs moves stale jobs from processing back to pending
func (q *PostgresQueue) RecoverStaleJobs(ctx context.Context) (int, error) {
	result, err := q.pool.Exec(ctx, `
		UPDATE analysis_jobs
		SET status = 'pending',
		    started_at = NULL,
		    worker_id = NULL,
		    queued_at = NOW()
		WHERE status = 'processing'
		  AND started_at < NOW() - $1::interval
		  AND COALESCE(attempts, 0) < COALESCE(max_attempts, 3)
	`, q.visibilityTimeout)

	if err != nil {
		return 0, err
	}

	return int(result.RowsAffected()), nil
}

// EnqueueImport adds an import job to the import queue
func (q *PostgresQueue) EnqueueImport(ctx context.Context, importID uuid.UUID) error {
	_, err := q.pool.Exec(ctx, `
		UPDATE enf_import_jobs
		SET status = 'pending',
		    queued_at = NOW()
		WHERE id = $1
	`, importID)

	if err != nil {
		return fmt.Errorf("failed to enqueue import: %w", err)
	}

	// Notify any listening workers
	q.pool.Exec(ctx, "SELECT pg_notify('import_queue', $1)", importID.String())

	return nil
}

// DequeueImport retrieves an import job from the import queue
func (q *PostgresQueue) DequeueImport(ctx context.Context, timeout time.Duration) (*uuid.UUID, error) {
	if timeout == 0 {
		timeout = DefaultBlockTimeout
	}

	deadline := time.Now().Add(timeout)
	pollInterval := time.Second

	for time.Now().Before(deadline) {
		importID, err := q.tryDequeueImport(ctx)
		if err != nil {
			return nil, err
		}
		if importID != nil {
			return importID, nil
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollInterval):
		}
	}

	return nil, nil
}

// tryDequeueImport attempts to claim a single import job
func (q *PostgresQueue) tryDequeueImport(ctx context.Context) (*uuid.UUID, error) {
	var importID uuid.UUID

	err := q.pool.QueryRow(ctx, `
		UPDATE enf_import_jobs
		SET status = 'downloading',
		    started_at = NOW(),
		    worker_id = $1,
		    attempts = COALESCE(attempts, 0) + 1
		WHERE id = (
			SELECT id FROM enf_import_jobs
			WHERE status = 'pending'
			ORDER BY queued_at NULLS LAST, created_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING id
	`, q.workerID).Scan(&importID)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to dequeue import: %w", err)
	}

	return &importID, nil
}

// CompleteImport marks an import job as completed
func (q *PostgresQueue) CompleteImport(ctx context.Context, importID uuid.UUID) error {
	// Import completion is handled by the importer
	return nil
}

// GetImportQueueLength returns the number of import jobs pending
func (q *PostgresQueue) GetImportQueueLength(ctx context.Context) (int64, error) {
	var count int64
	err := q.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM enf_import_jobs WHERE status = 'pending'
	`).Scan(&count)
	return count, err
}
