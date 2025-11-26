package database

import (
	"context"
	"embed"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// DB wraps the PostgreSQL connection pool
type DB struct {
	pool *pgxpool.Pool
}

// New creates a new database connection pool
func New(ctx context.Context, connString string) (*DB, error) {
	config, err := pgxpool.ParseConfig(connString)
	if err != nil {
		return nil, fmt.Errorf("failed to parse connection string: %w", err)
	}

	// Configure pool
	config.MaxConns = 20
	config.MinConns = 2
	config.MaxConnLifetime = time.Hour
	config.MaxConnIdleTime = 30 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection pool: %w", err)
	}

	// Test connection
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return &DB{pool: pool}, nil
}

// Close closes the database connection pool
func (db *DB) Close() {
	if db.pool != nil {
		db.pool.Close()
	}
}

// Ping checks the database connection
func (db *DB) Ping(ctx context.Context) error {
	return db.pool.Ping(ctx)
}

// Pool returns the underlying connection pool
func (db *DB) Pool() *pgxpool.Pool {
	return db.pool
}

// Migrate runs all database migrations
func (db *DB) Migrate(ctx context.Context) error {
	// Create migrations tracking table
	_, err := db.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)
	`)
	if err != nil {
		return fmt.Errorf("failed to create migrations table: %w", err)
	}

	// Read migration files
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("failed to read migrations: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		version := entry.Name()

		// Check if already applied
		var exists bool
		err := db.pool.QueryRow(ctx,
			"SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)",
			version,
		).Scan(&exists)
		if err != nil {
			return fmt.Errorf("failed to check migration status: %w", err)
		}

		if exists {
			continue
		}

		// Read and execute migration
		content, err := migrationsFS.ReadFile("migrations/" + version)
		if err != nil {
			return fmt.Errorf("failed to read migration %s: %w", version, err)
		}

		tx, err := db.pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("failed to begin transaction: %w", err)
		}

		_, err = tx.Exec(ctx, string(content))
		if err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("failed to execute migration %s: %w", version, err)
		}

		_, err = tx.Exec(ctx,
			"INSERT INTO schema_migrations (version) VALUES ($1)",
			version,
		)
		if err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("failed to record migration %s: %w", version, err)
		}

		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("failed to commit migration %s: %w", version, err)
		}
	}

	return nil
}

// ENFReference represents a single ENF measurement
type ENFReference struct {
	ID           int64
	Timestamp    time.Time
	FrequencyMHz int
	GridRegion   string
	Source       string
	Country      string
}

// InsertENFBatch inserts a batch of ENF reference data
func (db *DB) InsertENFBatch(ctx context.Context, refs []ENFReference) error {
	if len(refs) == 0 {
		return nil
	}

	// Use COPY for efficient bulk insert
	_, err := db.pool.CopyFrom(
		ctx,
		pgx.Identifier{"enf_reference"},
		[]string{"timestamp", "frequency_mhz", "grid_region", "source"},
		pgx.CopyFromSlice(len(refs), func(i int) ([]interface{}, error) {
			return []interface{}{
				refs[i].Timestamp,
				refs[i].FrequencyMHz,
				refs[i].GridRegion,
				refs[i].Source,
			}, nil
		}),
	)

	return err
}

// GetENFRange retrieves ENF reference data for a time range
func (db *DB) GetENFRange(ctx context.Context, region string, start, end time.Time) ([]ENFReference, error) {
	rows, err := db.pool.Query(ctx, `
		SELECT id, timestamp, frequency_mhz, grid_region, source
		FROM enf_reference
		WHERE grid_region = $1 AND timestamp >= $2 AND timestamp <= $3
		ORDER BY timestamp
	`, region, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var refs []ENFReference
	for rows.Next() {
		var ref ENFReference
		if err := rows.Scan(&ref.ID, &ref.Timestamp, &ref.FrequencyMHz, &ref.GridRegion, &ref.Source); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}

	return refs, rows.Err()
}

// GetENFCount returns the count of ENF records for a region
func (db *DB) GetENFCount(ctx context.Context, region string) (int64, error) {
	var count int64
	err := db.pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM enf_reference WHERE grid_region = $1",
		region,
	).Scan(&count)
	return count, err
}

// GetLatestENFTimestamp returns the latest timestamp in the ENF database
func (db *DB) GetLatestENFTimestamp(ctx context.Context, region, source string) (time.Time, error) {
	var ts time.Time
	err := db.pool.QueryRow(ctx, `
		SELECT COALESCE(MAX(timestamp), '1970-01-01'::timestamptz)
		FROM enf_reference
		WHERE grid_region = $1 AND source = $2
	`, region, source).Scan(&ts)
	return ts, err
}
