# Build stage with FFTW
FROM golang:1.25-bookworm AS builder

RUN apt-get update && apt-get install -y libfftw3-dev

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=1 go build -o api ./cmd/api
RUN CGO_ENABLED=1 go build -o worker ./cmd/worker

# Runtime stage
FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y libfftw3-3 ca-certificates && rm -rf /var/lib/apt/lists/*

COPY --from=builder /app/api /app/worker /usr/local/bin/

# Create uploads directory
RUN mkdir -p /app/uploads
WORKDIR /app

EXPOSE 8080

CMD ["api"]
