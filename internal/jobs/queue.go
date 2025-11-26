package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/valkey-io/valkey-go"
)

const (
	// Queue names
	QueuePending    = "auditify:jobs:pending"
	QueueProcessing = "auditify:jobs:processing"

	// Import queue names
	QueueImportPending    = "auditify:imports:pending"
	QueueImportProcessing = "auditify:imports:processing"

	// Key prefixes
	JobDataPrefix    = "auditify:job:"
	ImportDataPrefix = "auditify:import:"

	// Default timeouts
	DefaultVisibilityTimeout = 5 * time.Minute
	DefaultBlockTimeout      = 30 * time.Second
)

// Queue manages job queue operations using Valkey
type Queue struct {
	client            valkey.Client
	visibilityTimeout time.Duration
}

// QueueConfig holds queue configuration
type QueueConfig struct {
	Address           string
	VisibilityTimeout time.Duration
}

// NewQueue creates a new job queue
func NewQueue(ctx context.Context, config QueueConfig) (*Queue, error) {
	client, err := valkey.NewClient(valkey.ClientOption{
		InitAddress: []string{config.Address},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Valkey: %w", err)
	}

	// Test connection
	if err := client.Do(ctx, client.B().Ping().Build()).Error(); err != nil {
		client.Close()
		return nil, fmt.Errorf("failed to ping Valkey: %w", err)
	}

	visibilityTimeout := config.VisibilityTimeout
	if visibilityTimeout == 0 {
		visibilityTimeout = DefaultVisibilityTimeout
	}

	return &Queue{
		client:            client,
		visibilityTimeout: visibilityTimeout,
	}, nil
}

// Close closes the Valkey connection
func (q *Queue) Close() {
	q.client.Close()
}

// JobMessage represents a job in the queue
type JobMessage struct {
	ID        uuid.UUID `json:"id"`
	FilePath  string    `json:"file_path"`
	Region    string    `json:"region"`
	Country   string    `json:"country,omitempty"`
	DateHint  *string   `json:"date_hint,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ImportMessage represents an import job in the queue
type ImportMessage struct {
	ID uuid.UUID `json:"id"`
}

// Enqueue adds a job to the pending queue
func (q *Queue) Enqueue(ctx context.Context, job JobMessage) error {
	data, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("failed to marshal job: %w", err)
	}

	// Store job data
	jobKey := JobDataPrefix + job.ID.String()
	if err := q.client.Do(ctx, q.client.B().Set().Key(jobKey).Value(string(data)).Ex(24*time.Hour).Build()).Error(); err != nil {
		return fmt.Errorf("failed to store job data: %w", err)
	}

	// Add to pending queue
	if err := q.client.Do(ctx, q.client.B().Lpush().Key(QueuePending).Element(job.ID.String()).Build()).Error(); err != nil {
		return fmt.Errorf("failed to enqueue job: %w", err)
	}

	return nil
}

// Dequeue retrieves a job from the pending queue (blocking)
func (q *Queue) Dequeue(ctx context.Context, timeout time.Duration) (*JobMessage, error) {
	if timeout == 0 {
		timeout = DefaultBlockTimeout
	}

	// BRPOPLPUSH atomically moves item from pending to processing
	result := q.client.Do(ctx, q.client.B().Brpoplpush().Source(QueuePending).Destination(QueueProcessing).Timeout(float64(timeout.Seconds())).Build())

	if err := result.Error(); err != nil {
		if errors.Is(err, valkey.Nil) {
			return nil, nil // No job available
		}
		return nil, fmt.Errorf("failed to dequeue job: %w", err)
	}

	jobID, err := result.ToString()
	if err != nil {
		return nil, fmt.Errorf("failed to parse job ID: %w", err)
	}

	// Get job data
	jobKey := JobDataPrefix + jobID
	dataResult := q.client.Do(ctx, q.client.B().Get().Key(jobKey).Build())

	if err := dataResult.Error(); err != nil {
		// Job data missing - remove from processing and continue
		q.client.Do(ctx, q.client.B().Lrem().Key(QueueProcessing).Count(1).Element(jobID).Build())
		return nil, fmt.Errorf("job data not found: %w", err)
	}

	data, err := dataResult.ToString()
	if err != nil {
		return nil, fmt.Errorf("failed to get job data: %w", err)
	}

	var job JobMessage
	if err := json.Unmarshal([]byte(data), &job); err != nil {
		return nil, fmt.Errorf("failed to unmarshal job: %w", err)
	}

	return &job, nil
}

// Complete marks a job as completed and removes it from processing
func (q *Queue) Complete(ctx context.Context, jobID uuid.UUID) error {
	jobIDStr := jobID.String()

	// Remove from processing queue
	if err := q.client.Do(ctx, q.client.B().Lrem().Key(QueueProcessing).Count(1).Element(jobIDStr).Build()).Error(); err != nil {
		return fmt.Errorf("failed to remove from processing: %w", err)
	}

	// Delete job data
	jobKey := JobDataPrefix + jobIDStr
	if err := q.client.Do(ctx, q.client.B().Del().Key(jobKey).Build()).Error(); err != nil {
		return fmt.Errorf("failed to delete job data: %w", err)
	}

	return nil
}

// Fail marks a job as failed - optionally requeue for retry
func (q *Queue) Fail(ctx context.Context, jobID uuid.UUID, requeue bool) error {
	jobIDStr := jobID.String()

	// Remove from processing queue
	if err := q.client.Do(ctx, q.client.B().Lrem().Key(QueueProcessing).Count(1).Element(jobIDStr).Build()).Error(); err != nil {
		return fmt.Errorf("failed to remove from processing: %w", err)
	}

	if requeue {
		// Re-add to pending queue for retry
		if err := q.client.Do(ctx, q.client.B().Rpush().Key(QueuePending).Element(jobIDStr).Build()).Error(); err != nil {
			return fmt.Errorf("failed to requeue job: %w", err)
		}
	} else {
		// Delete job data
		jobKey := JobDataPrefix + jobIDStr
		if err := q.client.Do(ctx, q.client.B().Del().Key(jobKey).Build()).Error(); err != nil {
			return fmt.Errorf("failed to delete job data: %w", err)
		}
	}

	return nil
}

// GetQueueLength returns the number of jobs in the pending queue
func (q *Queue) GetQueueLength(ctx context.Context) (int64, error) {
	result := q.client.Do(ctx, q.client.B().Llen().Key(QueuePending).Build())
	if err := result.Error(); err != nil {
		return 0, err
	}
	return result.ToInt64()
}

// GetProcessingLength returns the number of jobs being processed
func (q *Queue) GetProcessingLength(ctx context.Context) (int64, error) {
	result := q.client.Do(ctx, q.client.B().Llen().Key(QueueProcessing).Build())
	if err := result.Error(); err != nil {
		return 0, err
	}
	return result.ToInt64()
}

// RecoverStaleJobs moves stale jobs from processing back to pending
// This handles jobs that crashed during processing
func (q *Queue) RecoverStaleJobs(ctx context.Context) (int, error) {
	recovered := 0

	// Get all jobs in processing
	result := q.client.Do(ctx, q.client.B().Lrange().Key(QueueProcessing).Start(0).Stop(-1).Build())
	if err := result.Error(); err != nil {
		return 0, err
	}

	jobIDs, err := result.AsStrSlice()
	if err != nil {
		return 0, err
	}

	for _, jobID := range jobIDs {
		jobKey := JobDataPrefix + jobID
		dataResult := q.client.Do(ctx, q.client.B().Get().Key(jobKey).Build())

		if dataResult.Error() != nil {
			// Job data missing - remove from processing
			q.client.Do(ctx, q.client.B().Lrem().Key(QueueProcessing).Count(1).Element(jobID).Build())
			continue
		}

		data, err := dataResult.ToString()
		if err != nil {
			continue
		}

		var job JobMessage
		if err := json.Unmarshal([]byte(data), &job); err != nil {
			continue
		}

		// Check if job is stale (older than visibility timeout)
		if time.Since(job.CreatedAt) > q.visibilityTimeout {
			// Move back to pending
			q.client.Do(ctx, q.client.B().Lrem().Key(QueueProcessing).Count(1).Element(jobID).Build())
			q.client.Do(ctx, q.client.B().Rpush().Key(QueuePending).Element(jobID).Build())
			recovered++
		}
	}

	return recovered, nil
}

// EnqueueImport adds an import job to the import queue
func (q *Queue) EnqueueImport(ctx context.Context, importID uuid.UUID) error {
	// Add to import pending queue
	if err := q.client.Do(ctx, q.client.B().Lpush().Key(QueueImportPending).Element(importID.String()).Build()).Error(); err != nil {
		return fmt.Errorf("failed to enqueue import: %w", err)
	}
	return nil
}

// DequeueImport retrieves an import job from the import queue (blocking)
func (q *Queue) DequeueImport(ctx context.Context, timeout time.Duration) (*uuid.UUID, error) {
	if timeout == 0 {
		timeout = DefaultBlockTimeout
	}

	result := q.client.Do(ctx, q.client.B().Brpoplpush().Source(QueueImportPending).Destination(QueueImportProcessing).Timeout(float64(timeout.Seconds())).Build())

	if err := result.Error(); err != nil {
		if errors.Is(err, valkey.Nil) {
			return nil, nil // No job available
		}
		return nil, fmt.Errorf("failed to dequeue import: %w", err)
	}

	importIDStr, err := result.ToString()
	if err != nil {
		return nil, fmt.Errorf("failed to parse import ID: %w", err)
	}

	importID, err := uuid.Parse(importIDStr)
	if err != nil {
		return nil, fmt.Errorf("failed to parse import UUID: %w", err)
	}

	return &importID, nil
}

// CompleteImport marks an import job as completed
func (q *Queue) CompleteImport(ctx context.Context, importID uuid.UUID) error {
	return q.client.Do(ctx, q.client.B().Lrem().Key(QueueImportProcessing).Count(1).Element(importID.String()).Build()).Error()
}

// GetImportQueueLength returns the number of import jobs pending
func (q *Queue) GetImportQueueLength(ctx context.Context) (int64, error) {
	result := q.client.Do(ctx, q.client.B().Llen().Key(QueueImportPending).Build())
	if err := result.Error(); err != nil {
		return 0, err
	}
	return result.ToInt64()
}
