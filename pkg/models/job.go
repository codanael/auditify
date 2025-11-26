package models

import (
	"time"

	"github.com/google/uuid"
)

// JobStatus represents the current state of an analysis job
type JobStatus string

const (
	JobStatusPending    JobStatus = "pending"
	JobStatusProcessing JobStatus = "processing"
	JobStatusCompleted  JobStatus = "completed"
	JobStatusFailed     JobStatus = "failed"
)

// Job represents an ENF analysis job
type Job struct {
	ID          uuid.UUID    `json:"id"`
	Status      JobStatus    `json:"status"`
	FilePath    string       `json:"file_path"`
	Region      string       `json:"region"`
	Country     string       `json:"country,omitempty"` // ISO 3166-1 alpha-2 country hint
	DateHint    *time.Time   `json:"date_hint,omitempty"`
	CreatedAt   time.Time    `json:"created_at"`
	CompletedAt *time.Time   `json:"completed_at,omitempty"`
	Result      *MatchResult `json:"result,omitempty"`
	Error       string       `json:"error,omitempty"`
}

// MatchResult contains the ENF matching results
type MatchResult struct {
	Timestamp        time.Time          `json:"timestamp"`
	Confidence       float64            `json:"confidence"`
	CorrelationPeak  float64            `json:"correlation_peak"`
	Region           string             `json:"region"`
	Alternatives     []AlternativeMatch `json:"alternatives,omitempty"`
}

// AlternativeMatch represents a possible alternative timestamp match
type AlternativeMatch struct {
	Timestamp   time.Time `json:"timestamp"`
	Confidence  float64   `json:"confidence"`
	Correlation float64   `json:"correlation"`
}

// ENFTrace represents the extracted ENF signal from audio
type ENFTrace struct {
	Frequencies []float64   `json:"frequencies"`
	Timestamps  []float64   `json:"timestamps"` // Seconds from start
	SampleRate  float64     `json:"sample_rate"`
	Duration    float64     `json:"duration"`
}
