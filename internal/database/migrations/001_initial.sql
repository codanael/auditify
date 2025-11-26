-- Migration: 001_initial
-- Description: Complete database schema for Auditify ENF analysis

-- ENF reference data table
CREATE TABLE IF NOT EXISTS enf_reference (
    id BIGSERIAL PRIMARY KEY,
    timestamp TIMESTAMPTZ NOT NULL,
    frequency_mhz INTEGER NOT NULL,  -- Millihertz deviation from nominal (e.g., 44 = 50.044 Hz)
    grid_region TEXT NOT NULL,       -- 'CE' for Continental Europe, 'GB' for Great Britain
    source TEXT NOT NULL,            -- 'RTE', 'TransnetBW', 'TenneT', etc.
    country TEXT,                    -- ISO 3166-1 alpha-2: 'DE', 'FR', 'GB'
    UNIQUE(timestamp, grid_region, country)
);

-- Indexes for efficient querying
CREATE INDEX IF NOT EXISTS idx_enf_timestamp ON enf_reference(timestamp);
CREATE INDEX IF NOT EXISTS idx_enf_region_time ON enf_reference(grid_region, timestamp);
CREATE INDEX IF NOT EXISTS idx_enf_source ON enf_reference(source);
CREATE INDEX IF NOT EXISTS idx_enf_country ON enf_reference(country);
CREATE INDEX IF NOT EXISTS idx_enf_country_time ON enf_reference(country, timestamp);

-- Analysis jobs table
CREATE TABLE IF NOT EXISTS analysis_jobs (
    id UUID PRIMARY KEY,
    status TEXT NOT NULL DEFAULT 'pending',  -- 'pending', 'processing', 'completed', 'failed'
    file_path TEXT NOT NULL,
    file_name TEXT,
    file_size BIGINT,
    grid_region TEXT NOT NULL DEFAULT 'CE',
    country_hint TEXT,
    date_hint TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    result JSONB,
    error TEXT,
    -- Queue management columns
    queued_at TIMESTAMPTZ,
    worker_id TEXT,
    attempts INTEGER DEFAULT 0,
    max_attempts INTEGER DEFAULT 3,

    CONSTRAINT valid_status CHECK (status IN ('pending', 'processing', 'completed', 'failed'))
);

-- Indexes for job queries
CREATE INDEX IF NOT EXISTS idx_jobs_status ON analysis_jobs(status);
CREATE INDEX IF NOT EXISTS idx_jobs_created ON analysis_jobs(created_at);
CREATE INDEX IF NOT EXISTS idx_analysis_jobs_pending_queue ON analysis_jobs(queued_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_analysis_jobs_processing ON analysis_jobs(started_at) WHERE status = 'processing';

-- ENF trace storage (for caching extracted traces)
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

-- Data sources registry - tracks available ENF data sources
CREATE TABLE IF NOT EXISTS enf_data_sources (
    id SERIAL PRIMARY KEY,
    source_id TEXT NOT NULL UNIQUE,      -- 'transnetbw', 'rte', 'nationalgrid', etc.
    display_name TEXT NOT NULL,           -- 'TransnetBW (Germany)'
    country TEXT NOT NULL,                -- ISO 3166-1 alpha-2: 'DE', 'FR', 'GB'
    grid_region TEXT NOT NULL,            -- 'CE', 'GB', 'Nordic'
    base_url TEXT,                        -- Base URL for data downloads
    format TEXT NOT NULL,                 -- 'osf_csv', 'transnetbw_direct', 'rte_direct'
    resolution_seconds INTEGER NOT NULL,  -- 1, 10, etc.
    nominal_frequency INTEGER NOT NULL DEFAULT 50, -- 50 Hz or 60 Hz
    available_from DATE,                  -- Earliest available data
    available_to DATE,                    -- Latest available data (NULL = ongoing)
    enabled BOOLEAN DEFAULT true,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW()
);

-- Data source sync status
CREATE TABLE IF NOT EXISTS enf_sync_status (
    source TEXT NOT NULL,
    country TEXT NOT NULL,
    grid_region TEXT NOT NULL,
    last_sync TIMESTAMPTZ,
    last_timestamp TIMESTAMPTZ,  -- Latest data timestamp we have
    record_count BIGINT DEFAULT 0,
    status TEXT DEFAULT 'idle',  -- 'idle', 'syncing', 'error'
    error TEXT,
    PRIMARY KEY (source, country)
);

-- Import jobs table - tracks bulk import operations
CREATE TABLE IF NOT EXISTS enf_import_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_id TEXT NOT NULL,
    country TEXT NOT NULL,
    year INTEGER NOT NULL,
    month INTEGER,                        -- NULL for full year import
    status TEXT NOT NULL DEFAULT 'pending', -- 'pending', 'downloading', 'importing', 'completed', 'failed'
    records_imported BIGINT DEFAULT 0,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    error TEXT,
    created_at TIMESTAMPTZ DEFAULT NOW(),
    -- Queue management columns
    queued_at TIMESTAMPTZ,
    worker_id TEXT,
    attempts INTEGER DEFAULT 0,
    max_attempts INTEGER DEFAULT 3,

    CONSTRAINT valid_import_status CHECK (status IN ('pending', 'downloading', 'importing', 'completed', 'failed'))
);

CREATE INDEX IF NOT EXISTS idx_import_jobs_status ON enf_import_jobs(status);
CREATE INDEX IF NOT EXISTS idx_import_jobs_pending_queue ON enf_import_jobs(queued_at) WHERE status = 'pending';

-- Insert known data sources (with accurate dates from power-grid-frequency.org)
INSERT INTO enf_data_sources (source_id, display_name, country, grid_region, base_url, format, resolution_seconds, nominal_frequency, available_from, available_to) VALUES
    ('transnetbw', 'TransnetBW (Germany)', 'DE', 'CE', 'https://osf.io', 'osf_csv', 1, 50, '2011-07-01', '2020-03-31'),
    ('rte', 'RTE (France)', 'FR', 'CE', 'https://osf.io', 'osf_csv', 10, 50, '2014-10-01', '2020-05-31'),
    ('nationalgrid', 'National Grid ESO (UK)', 'GB', 'GB', 'https://osf.io', 'osf_csv', 1, 50, '2014-01-01', '2019-12-31'),
    ('fingrid', 'Fingrid (Finland)', 'FI', 'Nordic', 'https://osf.io', 'osf_csv', 0.1, 50, '2015-01-01', '2019-12-31'),
    ('eirgrid', 'EirGrid (Ireland)', 'IE', 'GB', 'https://osf.io', 'osf_csv', 0.1, 50, '2014-01-01', '2017-12-31'),
    ('energinet_ce', 'Energinet (Denmark CE)', 'DK', 'CE', 'https://osf.io', 'osf_csv', 0.5, 50, '2018-01-01', '2019-12-31'),
    ('energinet_nordic', 'Energinet (Denmark Nordic)', 'DK', 'Nordic', 'https://osf.io', 'osf_csv', 1, 50, '2018-01-01', '2019-12-31'),
    ('svk', 'Svenska Kraftnät (Sweden)', 'SE', 'Nordic', 'https://osf.io', 'osf_csv', 0.02, 50, '2020-01-01', '2020-12-31')
ON CONFLICT (source_id) DO NOTHING;

-- Insert default sync status for known sources
INSERT INTO enf_sync_status (source, country, grid_region, status) VALUES
    ('TransnetBW', 'DE', 'CE', 'idle'),
    ('RTE', 'FR', 'CE', 'idle'),
    ('TenneT', 'NL', 'CE', 'idle'),
    ('Swissgrid', 'CH', 'CE', 'idle')
ON CONFLICT (source, country) DO NOTHING;
