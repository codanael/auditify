package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/auditify/auditify/internal/api"
	"github.com/auditify/auditify/internal/database"
	"github.com/auditify/auditify/internal/jobs"
)

func main() {
	ctx := context.Background()

	// Load configuration from environment
	port := getEnv("PORT", "8080")
	databaseURL := getEnv("DATABASE_URL", "postgres://auditify:auditify@localhost:5432/auditify?sslmode=disable")
	queueBackend := getEnv("QUEUE_BACKEND", "postgres") // "postgres" or "valkey"
	valkeyURL := getEnv("VALKEY_URL", "localhost:6379")
	uploadDir := getEnv("UPLOAD_DIR", "./uploads")

	// Load auth configuration
	adminKeys := getEnvList("ADMIN_API_KEYS")
	clientKeys := getEnvList("CLIENT_API_KEYS")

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
			WorkerID: "api",
		})
	default:
		log.Fatalf("Unknown queue backend: %s (use 'postgres' or 'valkey')", queueBackend)
	}
	defer queue.Close()

	// Create API config
	cfg := &api.Config{
		Port:      port,
		UploadDir: uploadDir,
		Auth: &api.AuthConfig{
			AdminKeys:            adminKeys,
			ClientKeys:           clientKeys,
			AllowUnauthenticated: len(adminKeys) == 0 && len(clientKeys) == 0, // Allow unauthenticated if no keys configured
		},
	}

	// Initialize server
	server, err := api.NewServer(cfg, db, queue)
	if err != nil {
		log.Fatalf("Failed to create server: %v", err)
	}

	// Start server in goroutine
	httpServer := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      server.Router(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	go func() {
		log.Printf("Starting API server on port %s", cfg.Port)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Failed to start server: %v", err)
		}
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	if err := server.Close(); err != nil {
		log.Printf("Error closing server resources: %v", err)
	}

	log.Println("Server exited")
}

func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultValue
}

func getEnvList(key string) []string {
	value := os.Getenv(key)
	if value == "" {
		return nil
	}
	// Split by comma and trim whitespace
	var result []string
	for _, v := range strings.Split(value, ",") {
		v = strings.TrimSpace(v)
		if v != "" {
			result = append(result, v)
		}
	}
	return result
}
