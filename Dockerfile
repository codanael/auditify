# Multi-stage build for Auditify ENF Analysis Service
# Stage 1: Build with CGO/FFTW support
FROM golang:1.25-bookworm AS builder

# Install FFTW development library for FFT operations
RUN apt-get update && apt-get install -y \
    libfftw3-dev \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

# Copy dependency files first (for better caching)
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build both binaries with CGO enabled for FFTW
RUN CGO_ENABLED=1 GOOS=linux go build -ldflags="-s -w" -o api ./cmd/api
RUN CGO_ENABLED=1 GOOS=linux go build -ldflags="-s -w" -o worker ./cmd/worker

# Stage 2: Runtime image
FROM debian:bookworm-slim

# Install runtime dependencies
# FFmpeg is needed for video-to-audio extraction
RUN apt-get update && apt-get install -y \
    libfftw3-double3 \
    ca-certificates \
    ffmpeg \
    && rm -rf /var/lib/apt/lists/* \
    && useradd -r -u 1000 auditify

# Copy binaries from builder
COPY --from=builder /app/api /usr/local/bin/
COPY --from=builder /app/worker /usr/local/bin/

# Create uploads directory with correct permissions
RUN mkdir -p /app/uploads && chown auditify:auditify /app/uploads

WORKDIR /app

# Run as non-root user
USER auditify

# API server port
EXPOSE 8080

# Default command
CMD ["api"]
