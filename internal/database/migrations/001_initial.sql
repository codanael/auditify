-- Migration: 001_initial
-- Description: Initial database schema for Auditify ENF analysis

-- ENF reference data table
CREATE TABLE IF NOT EXISTS enf_reference (
    id BIGSERIAL PRIMARY KEY,
    timestamp TIMESTAMPTZ NOT NULL,
    frequency_mhz INTEGER NOT NULL,  -- Millihertz deviation from nominal (e.g., 44 = 50.044 Hz)
    grid_region TEXT NOT NULL,       -- 'CE' for Continental Europe, 'GB' for Great Britain
    source TEXT NOT NULL,            -- 'RTE', 'TransnetBW', 'TenneT', etc.
    UNIQUE(timestamp, grid_region)
);

-- Indexes for efficient querying
CREATE INDEX IF NOT EXISTS idx_enf_timestamp ON enf_reference(timestamp);
CREATE INDEX IF NOT EXISTS idx_enf_region_time ON enf_reference(grid_region, timestamp);
CREATE INDEX IF NOT EXISTS idx_enf_source ON enf_reference(source);

-- Analysis jobs table
CREATE TABLE IF NOT EXISTS analysis_jobs (
    id UUID PRIMARY KEY,
    status TEXT NOT NULL DEFAULT 'pending',  -- 'pending', 'processing', 'completed', 'failed'
    file_path TEXT NOT NULL,
    file_name TEXT,
    file_size BIGINT,
    grid_region TEXT NOT NULL DEFAULT 'CE',
    date_hint TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    result JSONB,
    error TEXT,

    -- Constraints
    CONSTRAINT valid_status CHECK (status IN ('pending', 'processing', 'completed', 'failed'))
);

-- Index for job status queries
CREATE INDEX IF NOT EXISTS idx_jobs_status ON analysis_jobs(status);
CREATE INDEX IF NOT EXISTS idx_jobs_created ON analysis_jobs(created_at);

-- ENF trace storage (optional, for caching extracted traces)
CREATE TABLE IF NOT EXISTS enf_traces (
    id UUID PRIMARY KEY,
    job_id UUID REFERENCES analysis_jobs(id) ON DELETE CASCADE,
    frequencies DOUBLE PRECISION[] NOT NULL,
    timestamps DOUBLE PRECISION[] NOT NULL,
    sample_rate DOUBLE PRECISION NOT NULL,
    duration DOUBLE PRECISION NOT NULL,
    quality_score DOUBLE PRECISION,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_traces_job ON enf_traces(job_id);

-- Data source sync status
CREATE TABLE IF NOT EXISTS enf_sync_status (
    source TEXT PRIMARY KEY,
    grid_region TEXT NOT NULL,
    last_sync TIMESTAMPTZ,
    last_timestamp TIMESTAMPTZ,  -- Latest data timestamp we have
    record_count BIGINT DEFAULT 0,
    status TEXT DEFAULT 'idle',  -- 'idle', 'syncing', 'error'
    error TEXT
);

-- Insert default sync status for known sources
INSERT INTO enf_sync_status (source, grid_region, status) VALUES
    ('RTE', 'CE', 'idle'),
    ('TransnetBW', 'CE', 'idle'),
    ('TenneT', 'CE', 'idle'),
    ('Swissgrid', 'CE', 'idle')
ON CONFLICT (source) DO NOTHING;
