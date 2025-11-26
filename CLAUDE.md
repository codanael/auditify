# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Auditify is an ENF (Electrical Network Frequency) analysis service written in Go. It extracts ENF signals from audio/video files and matches them against reference grid frequency data to determine when and where recordings were made.

## Build and Run Commands

```bash
# Build both binaries (requires CGO and FFTW library)
CGO_ENABLED=1 go build -o api ./cmd/api
CGO_ENABLED=1 go build -o worker ./cmd/worker

# Run tests
go test ./...

# Run a single test file
go test ./internal/enf/...

# Run a specific test
go test -run TestExtractor ./internal/enf

# Run with Docker Compose (recommended for local development)
docker compose up --build

# Run migrations (handled automatically on startup)
# Migrations are in internal/database/migrations/
```

## Architecture

### Service Components

- **API Server** (`cmd/api/main.go`): REST API for job submission and status queries. Uses Gin framework.
- **Worker** (`cmd/worker/main.go`): Background worker that processes ENF analysis jobs from the queue.

### Core Packages

- `internal/enf/`: ENF extraction and matching algorithms
  - `extractor.go`: Extracts ENF signal using bandpass filtering + STFT
  - `matcher.go`: Two-phase matching (coarse + fine) against reference database
  - `filter.go`: Butterworth bandpass filter implementation
  - `stft.go` / `fftw.go`: STFT using FFTW library (requires CGO)

- `internal/audio/`: Audio/video decoding
  - `decoder.go`: WAV/MP3 decoding
  - `video.go`: Video-to-audio extraction using FFmpeg

- `internal/jobs/`: Job queue using PostgreSQL
  - `interface.go`: `JobQueue` interface definition
  - `pgqueue.go`: PostgreSQL-based queue using `SELECT FOR UPDATE SKIP LOCKED`
  - `worker.go`: Job processing logic

- `internal/database/`: PostgreSQL operations and migrations

- `internal/griddata/`: ENF reference data fetchers for TSO APIs

### Key Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `DATABASE_URL` | `postgres://auditify:auditify@localhost:5432/auditify` | PostgreSQL connection |
| `WORKER_CONCURRENCY` | `4` | Number of worker goroutines |
| `GRID_REGION` | `CE` | Default grid region (CE=Continental Europe, GB=Great Britain) |

### API Endpoints

- `POST /api/v1/jobs` - Submit audio/video file for analysis
- `GET /api/v1/jobs/:id` - Get job status and results
- `GET /api/v1/jobs/:id/enf` - Get extracted ENF trace
- `POST /api/v1/admin/import` - Import reference ENF data (admin)

### Data Flow

1. Client uploads audio/video file → API saves file, creates job, enqueues
2. Worker dequeues job → Extracts audio (FFmpeg for video) → Bandpass filter → STFT → Peak extraction
3. Matcher performs coarse search (15-min resolution) → Fine search (1-sec resolution)
4. Results stored in PostgreSQL, client polls for completion

## Dependencies

- **FFTW3**: Required for FFT operations (install `libfftw3-dev` on Debian/Ubuntu)
- **FFmpeg**: Required at runtime for video-to-audio extraction
- **PostgreSQL 18**: Primary database and job queue
