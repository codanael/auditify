package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// JobQueue defines the interface for job queue operations
// This allows switching between different queue backends (Valkey, PostgreSQL, etc.)
type JobQueue interface {
	// Enqueue adds a job to the pending queue
	Enqueue(ctx context.Context, job JobMessage) error

	// Dequeue retrieves a job from the pending queue (blocking)
	Dequeue(ctx context.Context, timeout time.Duration) (*JobMessage, error)

	// Complete marks a job as completed
	Complete(ctx context.Context, jobID uuid.UUID) error

	// Fail marks a job as failed, optionally requeueing it
	Fail(ctx context.Context, jobID uuid.UUID, requeue bool) error

	// GetQueueLength returns the number of jobs in the pending queue
	GetQueueLength(ctx context.Context) (int64, error)

	// GetProcessingLength returns the number of jobs being processed
	GetProcessingLength(ctx context.Context) (int64, error)

	// RecoverStaleJobs moves stale jobs from processing back to pending
	RecoverStaleJobs(ctx context.Context) (int, error)

	// EnqueueImport adds an import job to the import queue
	EnqueueImport(ctx context.Context, importID uuid.UUID) error

	// DequeueImport retrieves an import job from the import queue
	DequeueImport(ctx context.Context, timeout time.Duration) (*uuid.UUID, error)

	// CompleteImport marks an import job as completed
	CompleteImport(ctx context.Context, importID uuid.UUID) error

	// GetImportQueueLength returns the number of import jobs pending
	GetImportQueueLength(ctx context.Context) (int64, error)

	// Close releases queue resources
	Close()
}

// Verify that both implementations satisfy the interface
var _ JobQueue = (*Queue)(nil)
var _ JobQueue = (*PostgresQueue)(nil)
