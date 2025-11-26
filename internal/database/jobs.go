package database

import (
	"context"
	"encoding/json"
	"time"

	"github.com/auditify/auditify/pkg/models"
	"github.com/google/uuid"
)

// CreateJob creates a new analysis job
func (db *DB) CreateJob(ctx context.Context, job *models.Job) error {
	_, err := db.pool.Exec(ctx, `
		INSERT INTO analysis_jobs (id, status, file_path, file_name, file_size, grid_region, country_hint, date_hint, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`,
		job.ID,
		job.Status,
		job.FilePath,
		"", // file_name - can be added later
		0,  // file_size - can be added later
		job.Region,
		nullIfEmpty(job.Country),
		job.DateHint,
		job.CreatedAt,
	)
	return err
}

// nullIfEmpty returns nil if the string is empty
func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// GetJob retrieves a job by ID
func (db *DB) GetJob(ctx context.Context, id uuid.UUID) (*models.Job, error) {
	var job models.Job
	var resultJSON []byte
	var dateHint *time.Time
	var completedAt *time.Time
	var errorStr *string
	var countryHint *string

	err := db.pool.QueryRow(ctx, `
		SELECT id, status, file_path, grid_region, country_hint, date_hint, created_at, completed_at, result, error
		FROM analysis_jobs
		WHERE id = $1
	`, id).Scan(
		&job.ID,
		&job.Status,
		&job.FilePath,
		&job.Region,
		&countryHint,
		&dateHint,
		&job.CreatedAt,
		&completedAt,
		&resultJSON,
		&errorStr,
	)
	if err != nil {
		return nil, err
	}

	job.DateHint = dateHint
	job.CompletedAt = completedAt
	if errorStr != nil {
		job.Error = *errorStr
	}
	if countryHint != nil {
		job.Country = *countryHint
	}

	// Parse result JSON if present
	if len(resultJSON) > 0 {
		var result models.MatchResult
		if err := json.Unmarshal(resultJSON, &result); err == nil {
			job.Result = &result
		}
	}

	return &job, nil
}

// UpdateJobStatus updates the status of a job
func (db *DB) UpdateJobStatus(ctx context.Context, id uuid.UUID, status models.JobStatus) error {
	query := `UPDATE analysis_jobs SET status = $2`
	args := []interface{}{id, status}

	if status == models.JobStatusProcessing {
		query += `, started_at = NOW()`
	}

	query += ` WHERE id = $1`

	_, err := db.pool.Exec(ctx, query, args...)
	return err
}

// CompleteJob marks a job as completed with results
func (db *DB) CompleteJob(ctx context.Context, id uuid.UUID, result *models.MatchResult) error {
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return err
	}

	_, err = db.pool.Exec(ctx, `
		UPDATE analysis_jobs
		SET status = 'completed', completed_at = NOW(), result = $2
		WHERE id = $1
	`, id, resultJSON)
	return err
}

// FailJob marks a job as failed with an error message
func (db *DB) FailJob(ctx context.Context, id uuid.UUID, errMsg string) error {
	_, err := db.pool.Exec(ctx, `
		UPDATE analysis_jobs
		SET status = 'failed', completed_at = NOW(), error = $2
		WHERE id = $1
	`, id, errMsg)
	return err
}

// DeleteJob deletes a job by ID
func (db *DB) DeleteJob(ctx context.Context, id uuid.UUID) error {
	_, err := db.pool.Exec(ctx, `DELETE FROM analysis_jobs WHERE id = $1`, id)
	return err
}

// ListJobs retrieves jobs with optional filtering
func (db *DB) ListJobs(ctx context.Context, status *models.JobStatus, limit, offset int) ([]models.Job, error) {
	query := `
		SELECT id, status, file_path, grid_region, country_hint, date_hint, created_at, completed_at, result, error
		FROM analysis_jobs
	`
	args := []interface{}{}

	if status != nil {
		query += ` WHERE status = $1`
		args = append(args, *status)
	}

	query += ` ORDER BY created_at DESC LIMIT $` + string(rune('0'+len(args)+1))
	args = append(args, limit)

	query += ` OFFSET $` + string(rune('0'+len(args)+1))
	args = append(args, offset)

	rows, err := db.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []models.Job
	for rows.Next() {
		var job models.Job
		var resultJSON []byte
		var dateHint *time.Time
		var completedAt *time.Time
		var errorStr *string
		var countryHint *string

		err := rows.Scan(
			&job.ID,
			&job.Status,
			&job.FilePath,
			&job.Region,
			&countryHint,
			&dateHint,
			&job.CreatedAt,
			&completedAt,
			&resultJSON,
			&errorStr,
		)
		if err != nil {
			return nil, err
		}

		job.DateHint = dateHint
		job.CompletedAt = completedAt
		if errorStr != nil {
			job.Error = *errorStr
		}
		if countryHint != nil {
			job.Country = *countryHint
		}
		if len(resultJSON) > 0 {
			var result models.MatchResult
			if err := json.Unmarshal(resultJSON, &result); err == nil {
				job.Result = &result
			}
		}

		jobs = append(jobs, job)
	}

	return jobs, rows.Err()
}

// GetPendingJobs retrieves jobs that are pending processing
func (db *DB) GetPendingJobs(ctx context.Context, limit int) ([]models.Job, error) {
	status := models.JobStatusPending
	return db.ListJobs(ctx, &status, limit, 0)
}

// StoreENFTrace stores an extracted ENF trace
func (db *DB) StoreENFTrace(ctx context.Context, jobID uuid.UUID, trace *models.ENFTrace, qualityScore float64) error {
	id := uuid.New()
	_, err := db.pool.Exec(ctx, `
		INSERT INTO enf_traces (id, job_id, frequencies, timestamps, sample_rate, duration, quality_score)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`,
		id,
		jobID,
		trace.Frequencies,
		trace.Timestamps,
		trace.SampleRate,
		trace.Duration,
		qualityScore,
	)
	return err
}

// GetENFTrace retrieves an ENF trace for a job
func (db *DB) GetENFTrace(ctx context.Context, jobID uuid.UUID) (*models.ENFTrace, error) {
	var trace models.ENFTrace
	err := db.pool.QueryRow(ctx, `
		SELECT frequencies, timestamps, sample_rate, duration
		FROM enf_traces
		WHERE job_id = $1
	`, jobID).Scan(
		&trace.Frequencies,
		&trace.Timestamps,
		&trace.SampleRate,
		&trace.Duration,
	)
	if err != nil {
		return nil, err
	}
	return &trace, nil
}
