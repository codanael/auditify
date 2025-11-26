-- Migration: 003_postgres_queue
-- Description: Add queue management columns to support PostgreSQL-based job queue
-- This replaces the need for Valkey/Redis

-- Add queue-related columns to analysis_jobs
ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS queued_at TIMESTAMPTZ;
ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS worker_id TEXT;
ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS attempts INTEGER DEFAULT 0;
ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS max_attempts INTEGER DEFAULT 3;

-- Update existing jobs: set queued_at to created_at for pending jobs
UPDATE analysis_jobs
SET queued_at = COALESCE(queued_at, created_at)
WHERE status = 'pending' AND queued_at IS NULL;

-- Index for efficient queue operations (pending jobs ordered by queue time)
CREATE INDEX IF NOT EXISTS idx_analysis_jobs_pending_queue
    ON analysis_jobs(queued_at)
    WHERE status = 'pending';

-- Index for processing jobs (for stale job detection)
CREATE INDEX IF NOT EXISTS idx_analysis_jobs_processing
    ON analysis_jobs(started_at)
    WHERE status = 'processing';

-- Add queue columns to import jobs table
ALTER TABLE enf_import_jobs ADD COLUMN IF NOT EXISTS queued_at TIMESTAMPTZ;
ALTER TABLE enf_import_jobs ADD COLUMN IF NOT EXISTS worker_id TEXT;
ALTER TABLE enf_import_jobs ADD COLUMN IF NOT EXISTS attempts INTEGER DEFAULT 0;
ALTER TABLE enf_import_jobs ADD COLUMN IF NOT EXISTS max_attempts INTEGER DEFAULT 3;

-- Update existing import jobs
UPDATE enf_import_jobs
SET queued_at = COALESCE(queued_at, created_at)
WHERE status = 'pending' AND queued_at IS NULL;

-- Index for import job queue
CREATE INDEX IF NOT EXISTS idx_import_jobs_pending_queue
    ON enf_import_jobs(queued_at)
    WHERE status = 'pending';
