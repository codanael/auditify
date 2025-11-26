package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/auditify/auditify/internal/jobs"
)

func main() {
	// Load configuration from environment
	cfg := &jobs.WorkerConfig{
		DatabaseURL: getEnv("DATABASE_URL", "postgres://auditify:auditify@localhost:5432/auditify?sslmode=disable"),
		ValkeyURL:   getEnv("VALKEY_URL", "localhost:6379"),
		UploadDir:   getEnv("UPLOAD_DIR", "./uploads"),
		Concurrency: 4,
	}

	// Initialize worker
	worker, err := jobs.NewWorker(cfg)
	if err != nil {
		log.Fatalf("Failed to create worker: %v", err)
	}

	// Create cancellable context
	ctx, cancel := context.WithCancel(context.Background())

	// Start worker in goroutine
	go func() {
		log.Println("Starting ENF analysis worker...")
		if err := worker.Start(ctx); err != nil {
			log.Printf("Worker error: %v", err)
		}
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down worker...")
	cancel()

	if err := worker.Close(); err != nil {
		log.Printf("Error closing worker resources: %v", err)
	}

	log.Println("Worker exited")
}

func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultValue
}
