package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/auditify/auditify/internal/database"
	"github.com/auditify/auditify/internal/jobs"
)

func main() {
	ctx := context.Background()

	// Load configuration from environment
	databaseURL := getEnv("DATABASE_URL", "postgres://auditify:auditify@localhost:5432/auditify?sslmode=disable")
	queueBackend := getEnv("QUEUE_BACKEND", "postgres") // "postgres" or "valkey"
	valkeyURL := getEnv("VALKEY_URL", "localhost:6379")
	concurrency := getEnvInt("WORKER_CONCURRENCY", 4)
	region := getEnv("GRID_REGION", "CE")
	workerID := getEnv("WORKER_ID", "")

	// Connect to database
	log.Println("Connecting to database...")
	db, err := database.New(ctx, databaseURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer db.Close()

	// Run migrations
	log.Println("Running database migrations...")
	if err := db.Migrate(ctx); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	// Initialize job queue based on configuration
	var queue jobs.JobQueue
	switch queueBackend {
	case "valkey", "redis":
		log.Println("Connecting to Valkey queue...")
		valkeyQueue, err := jobs.NewQueue(ctx, jobs.QueueConfig{
			Address: valkeyURL,
		})
		if err != nil {
			log.Fatalf("Failed to connect to Valkey: %v", err)
		}
		queue = valkeyQueue
	case "postgres", "pg":
		log.Println("Using PostgreSQL-based queue...")
		queue = jobs.NewPostgresQueue(db.Pool(), jobs.PostgresQueueConfig{
			WorkerID: workerID,
		})
	default:
		log.Fatalf("Unknown queue backend: %s (use 'postgres' or 'valkey')", queueBackend)
	}
	defer queue.Close()

	// Create worker config
	config := jobs.DefaultWorkerConfig()
	config.Concurrency = concurrency
	config.Region = region

	// Initialize worker
	log.Println("Initializing ENF analysis worker...")
	worker, err := jobs.NewWorker(queue, db, config)
	if err != nil {
		log.Fatalf("Failed to create worker: %v", err)
	}
	defer worker.Close()

	// Recover any stale jobs from previous runs
	log.Println("Recovering stale jobs...")
	recovered, err := worker.RecoverStaleJobs(ctx)
	if err != nil {
		log.Printf("Warning: Failed to recover stale jobs: %v", err)
	} else if recovered > 0 {
		log.Printf("Recovered %d stale jobs", recovered)
	}

	// Create cancellable context
	ctx, cancel := context.WithCancel(context.Background())

	// Start worker in goroutine
	errCh := make(chan error, 1)
	go func() {
		log.Printf("Starting ENF analysis worker with %d goroutines...", config.Concurrency)
		errCh <- worker.Start(ctx)
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-quit:
		log.Println("Received shutdown signal...")
	case err := <-errCh:
		if err != nil && err != context.Canceled {
			log.Printf("Worker error: %v", err)
		}
	}

	log.Println("Shutting down worker...")
	cancel()

	// Wait for worker to finish
	if err := <-errCh; err != nil && err != context.Canceled {
		log.Printf("Worker shutdown error: %v", err)
	}

	log.Println("Worker exited")
}

func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value, exists := os.LookupEnv(key); exists {
		if i, err := strconv.Atoi(value); err == nil {
			return i
		}
	}
	return defaultValue
}
