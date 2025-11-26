package jobs

import (
	"time"

	"github.com/google/uuid"
)

// Queue constants for key prefixes (kept for compatibility)
const (
	QueuePending     = "auditify:jobs:pending"
	QueueProcessing  = "auditify:jobs:processing"
	JobDataPrefix    = "auditify:job:"
	ImportQueueKey   = "auditify:imports:pending"
	ImportProcessing = "auditify:imports:processing"
)

// Default timeouts
const (
	DefaultVisibilityTimeout = 5 * time.Minute  // Time before a job is considered stale
	DefaultBlockTimeout      = 30 * time.Second // Default blocking timeout for dequeue
)

// JobMessage represents a job in the queue
type JobMessage struct {
	ID        uuid.UUID `json:"id"`
	FilePath  string    `json:"file_path"`
	Region    string    `json:"region"`
	Country   string    `json:"country,omitempty"`
	DateHint  *string   `json:"date_hint,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}
