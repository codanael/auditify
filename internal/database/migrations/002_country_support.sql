-- Migration: 002_country_support
-- Description: Add country support for ENF data and data sources registry

-- Add country column to enf_reference
ALTER TABLE enf_reference ADD COLUMN IF NOT EXISTS country TEXT;

-- Update unique constraint to include country (drop old, create new)
ALTER TABLE enf_reference DROP CONSTRAINT IF EXISTS enf_reference_timestamp_grid_region_key;
ALTER TABLE enf_reference ADD CONSTRAINT enf_reference_timestamp_region_country_key
    UNIQUE(timestamp, grid_region, country);

-- Add index for country queries
CREATE INDEX IF NOT EXISTS idx_enf_country ON enf_reference(country);
CREATE INDEX IF NOT EXISTS idx_enf_country_time ON enf_reference(country, timestamp);

-- Add country hint to analysis_jobs
ALTER TABLE analysis_jobs ADD COLUMN IF NOT EXISTS country_hint TEXT;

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

-- Add country column to sync status FIRST
ALTER TABLE enf_sync_status ADD COLUMN IF NOT EXISTS country TEXT;

-- Update existing sync status records with country
UPDATE enf_sync_status SET country = 'DE' WHERE source = 'TransnetBW' AND country IS NULL;
UPDATE enf_sync_status SET country = 'FR' WHERE source = 'RTE' AND country IS NULL;
UPDATE enf_sync_status SET country = 'NL' WHERE source = 'TenneT' AND country IS NULL;
UPDATE enf_sync_status SET country = 'CH' WHERE source = 'Swissgrid' AND country IS NULL;

-- Set default for any remaining rows
UPDATE enf_sync_status SET country = 'DE' WHERE country IS NULL;

-- Now we can change the primary key
ALTER TABLE enf_sync_status DROP CONSTRAINT IF EXISTS enf_sync_status_pkey;
ALTER TABLE enf_sync_status ADD PRIMARY KEY (source, country);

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

    CONSTRAINT valid_import_status CHECK (status IN ('pending', 'downloading', 'importing', 'completed', 'failed'))
);

CREATE INDEX IF NOT EXISTS idx_import_jobs_status ON enf_import_jobs(status);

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
ON CONFLICT (source_id) DO UPDATE SET
    display_name = EXCLUDED.display_name,
    base_url = EXCLUDED.base_url,
    resolution_seconds = EXCLUDED.resolution_seconds,
    available_from = EXCLUDED.available_from,
    available_to = EXCLUDED.available_to,
    updated_at = NOW();

-- Update existing enf_reference records (assume German data if source is TransnetBW)
UPDATE enf_reference SET country = 'DE' WHERE source = 'TransnetBW' AND country IS NULL;
UPDATE enf_reference SET country = 'FR' WHERE source = 'RTE' AND country IS NULL;
