package database

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// DataSource represents an ENF data source configuration
type DataSource struct {
	ID             int        `json:"id"`
	SourceID       string     `json:"source_id"`
	DisplayName    string     `json:"display_name"`
	Country        string     `json:"country"`
	GridRegion     string     `json:"grid_region"`
	BaseURL        string     `json:"base_url,omitempty"`
	Format         string     `json:"format"`
	ResolutionSecs int        `json:"resolution_seconds"`
	NominalFreq    int        `json:"nominal_frequency"`
	AvailableFrom  *time.Time `json:"available_from,omitempty"`
	AvailableTo    *time.Time `json:"available_to,omitempty"`
	Enabled        bool       `json:"enabled"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// ImportJob represents a bulk ENF data import job
type ImportJob struct {
	ID              uuid.UUID  `json:"id"`
	SourceID        string     `json:"source_id"`
	Country         string     `json:"country"`
	Year            int        `json:"year"`
	Month           *int       `json:"month,omitempty"`
	Status          string     `json:"status"`
	RecordsImported int64      `json:"records_imported"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
	Error           string     `json:"error,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

// ENFDataStats represents statistics about ENF reference data
type ENFDataStats struct {
	TotalRecords   int64            `json:"total_records"`
	ByCountry      map[string]int64 `json:"by_country"`
	BySource       map[string]int64 `json:"by_source"`
	EarliestRecord *time.Time       `json:"earliest_record,omitempty"`
	LatestRecord   *time.Time       `json:"latest_record,omitempty"`
}

// ListDataSources returns all configured data sources
func (db *DB) ListDataSources(ctx context.Context) ([]DataSource, error) {
	rows, err := db.pool.Query(ctx, `
		SELECT id, source_id, display_name, country, grid_region,
		       COALESCE(base_url, ''), format, resolution_seconds, nominal_frequency,
		       available_from, available_to, enabled, created_at, updated_at
		FROM enf_data_sources
		ORDER BY country, source_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sources []DataSource
	for rows.Next() {
		var src DataSource
		if err := rows.Scan(
			&src.ID, &src.SourceID, &src.DisplayName, &src.Country, &src.GridRegion,
			&src.BaseURL, &src.Format, &src.ResolutionSecs, &src.NominalFreq,
			&src.AvailableFrom, &src.AvailableTo, &src.Enabled, &src.CreatedAt, &src.UpdatedAt,
		); err != nil {
			return nil, err
		}
		sources = append(sources, src)
	}

	return sources, rows.Err()
}

// GetDataSource returns a specific data source by ID
func (db *DB) GetDataSource(ctx context.Context, sourceID string) (*DataSource, error) {
	var src DataSource
	err := db.pool.QueryRow(ctx, `
		SELECT id, source_id, display_name, country, grid_region,
		       COALESCE(base_url, ''), format, resolution_seconds, nominal_frequency,
		       available_from, available_to, enabled, created_at, updated_at
		FROM enf_data_sources
		WHERE source_id = $1
	`, sourceID).Scan(
		&src.ID, &src.SourceID, &src.DisplayName, &src.Country, &src.GridRegion,
		&src.BaseURL, &src.Format, &src.ResolutionSecs, &src.NominalFreq,
		&src.AvailableFrom, &src.AvailableTo, &src.Enabled, &src.CreatedAt, &src.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &src, nil
}

// CreateImportJob creates a new import job record
func (db *DB) CreateImportJob(ctx context.Context, sourceID, country string, year int, month *int) (*ImportJob, error) {
	job := &ImportJob{
		ID:        uuid.New(),
		SourceID:  sourceID,
		Country:   country,
		Year:      year,
		Month:     month,
		Status:    "pending",
		CreatedAt: time.Now().UTC(),
	}

	_, err := db.pool.Exec(ctx, `
		INSERT INTO enf_import_jobs (id, source_id, country, year, month, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, job.ID, job.SourceID, job.Country, job.Year, job.Month, job.Status, job.CreatedAt)

	if err != nil {
		return nil, err
	}

	return job, nil
}

// GetImportJob retrieves an import job by ID
func (db *DB) GetImportJob(ctx context.Context, id uuid.UUID) (*ImportJob, error) {
	var job ImportJob
	var errStr *string

	err := db.pool.QueryRow(ctx, `
		SELECT id, source_id, country, year, month, status, records_imported,
		       started_at, completed_at, error, created_at
		FROM enf_import_jobs
		WHERE id = $1
	`, id).Scan(
		&job.ID, &job.SourceID, &job.Country, &job.Year, &job.Month, &job.Status,
		&job.RecordsImported, &job.StartedAt, &job.CompletedAt, &errStr, &job.CreatedAt,
	)

	if err != nil {
		return nil, err
	}

	if errStr != nil {
		job.Error = *errStr
	}

	return &job, nil
}

// UpdateImportJobStatus updates the status of an import job
func (db *DB) UpdateImportJobStatus(ctx context.Context, id uuid.UUID, status string, recordsImported int64, errMsg string) error {
	now := time.Now().UTC()

	var completedAt *time.Time
	if status == "completed" || status == "failed" {
		completedAt = &now
	}

	var startedAt *time.Time
	if status == "downloading" || status == "importing" {
		startedAt = &now
	}

	_, err := db.pool.Exec(ctx, `
		UPDATE enf_import_jobs
		SET status = $2,
		    records_imported = $3,
		    error = NULLIF($4, ''),
		    started_at = COALESCE(started_at, $5),
		    completed_at = $6
		WHERE id = $1
	`, id, status, recordsImported, errMsg, startedAt, completedAt)

	return err
}

// GetENFDataStats returns statistics about ENF reference data
func (db *DB) GetENFDataStats(ctx context.Context) (*ENFDataStats, error) {
	stats := &ENFDataStats{
		ByCountry: make(map[string]int64),
		BySource:  make(map[string]int64),
	}

	// Total count
	err := db.pool.QueryRow(ctx, "SELECT COUNT(*) FROM enf_reference").Scan(&stats.TotalRecords)
	if err != nil {
		return nil, err
	}

	// Count by country
	rows, err := db.pool.Query(ctx, `
		SELECT COALESCE(country, 'unknown'), COUNT(*)
		FROM enf_reference
		GROUP BY country
	`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var country string
		var count int64
		if err := rows.Scan(&country, &count); err != nil {
			rows.Close()
			return nil, err
		}
		stats.ByCountry[country] = count
	}
	rows.Close()

	// Count by source
	rows, err = db.pool.Query(ctx, `
		SELECT source, COUNT(*)
		FROM enf_reference
		GROUP BY source
	`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var source string
		var count int64
		if err := rows.Scan(&source, &count); err != nil {
			rows.Close()
			return nil, err
		}
		stats.BySource[source] = count
	}
	rows.Close()

	// Time range
	var earliest, latest *time.Time
	err = db.pool.QueryRow(ctx, `
		SELECT MIN(timestamp), MAX(timestamp) FROM enf_reference
	`).Scan(&earliest, &latest)
	if err != nil {
		return nil, err
	}
	stats.EarliestRecord = earliest
	stats.LatestRecord = latest

	return stats, nil
}

// GetENFRangeByCountry retrieves ENF reference data filtered by country
func (db *DB) GetENFRangeByCountry(ctx context.Context, region, country string, start, end time.Time) ([]ENFReference, error) {
	query := `
		SELECT id, timestamp, frequency_mhz, grid_region, source, COALESCE(country, '')
		FROM enf_reference
		WHERE grid_region = $1 AND timestamp >= $2 AND timestamp <= $3
	`
	args := []interface{}{region, start, end}

	if country != "" {
		query += " AND country = $4"
		args = append(args, country)
	}
	query += " ORDER BY timestamp"

	rows, err := db.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var refs []ENFReference
	for rows.Next() {
		var ref ENFReference
		if err := rows.Scan(&ref.ID, &ref.Timestamp, &ref.FrequencyMHz, &ref.GridRegion, &ref.Source, &ref.Country); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}

	return refs, rows.Err()
}

// InsertENFBatchWithCountry inserts a batch of ENF reference data with country
func (db *DB) InsertENFBatchWithCountry(ctx context.Context, refs []ENFReference) error {
	if len(refs) == 0 {
		return nil
	}

	// Use transaction with batch inserts
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	for _, ref := range refs {
		_, err := tx.Exec(ctx, `
			INSERT INTO enf_reference (timestamp, frequency_mhz, grid_region, source, country)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (timestamp, grid_region, country) DO UPDATE SET
			frequency_mhz = EXCLUDED.frequency_mhz
		`, ref.Timestamp, ref.FrequencyMHz, ref.GridRegion, ref.Source, ref.Country)
		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}
