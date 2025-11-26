package jobs

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/auditify/auditify/internal/audio"
	"github.com/auditify/auditify/internal/database"
	"github.com/auditify/auditify/internal/enf"
	"github.com/auditify/auditify/pkg/models"
)

// WorkerConfig holds the worker configuration
type WorkerConfig struct {
	Concurrency int           // Number of concurrent workers
	PollTimeout time.Duration // Timeout for blocking dequeue
	Region      string        // Default grid region
}

// DefaultWorkerConfig returns sensible defaults
func DefaultWorkerConfig() WorkerConfig {
	return WorkerConfig{
		Concurrency: 4,
		PollTimeout: 30 * time.Second,
		Region:      "CE",
	}
}

// Worker processes ENF analysis jobs from the queue
type Worker struct {
	config    WorkerConfig
	queue     *Queue
	db        *database.DB
	extractor *enf.Extractor
	matcher   *enf.Matcher
	importer  *enf.Importer

	wg     sync.WaitGroup
	stopCh chan struct{}
}

// NewWorker creates a new worker instance
func NewWorker(queue *Queue, db *database.DB, config WorkerConfig) (*Worker, error) {
	if config.Concurrency < 1 {
		config.Concurrency = 1
	}
	if config.PollTimeout == 0 {
		config.PollTimeout = 30 * time.Second
	}

	// Create ENF extractor
	extractorConfig := enf.DefaultExtractorConfig()
	extractor := enf.NewExtractor(extractorConfig)

	// Create ENF matcher
	matcherConfig := enf.DefaultMatchConfig()
	if config.Region != "" {
		matcherConfig.Region = config.Region
	}
	matcher := enf.NewMatcher(db, matcherConfig)

	// Create ENF importer
	importer := enf.NewImporter(db)

	return &Worker{
		config:    config,
		queue:     queue,
		db:        db,
		extractor: extractor,
		matcher:   matcher,
		importer:  importer,
		stopCh:    make(chan struct{}),
	}, nil
}

// Start begins processing jobs from the queue
func (w *Worker) Start(ctx context.Context) error {
	log.Printf("Starting %d worker goroutines", w.config.Concurrency)

	// Start worker goroutines for analysis jobs
	for i := 0; i < w.config.Concurrency; i++ {
		w.wg.Add(1)
		go w.workerLoop(ctx, i)
	}

	// Start a single goroutine for import jobs (they're slow/rare)
	w.wg.Add(1)
	go w.importWorkerLoop(ctx)

	// Wait for context cancellation
	<-ctx.Done()

	// Signal workers to stop
	close(w.stopCh)

	// Wait for all workers to finish
	w.wg.Wait()

	return ctx.Err()
}

// Close releases worker resources
func (w *Worker) Close() error {
	// No resources to release currently
	return nil
}

// workerLoop is the main processing loop for a single worker
func (w *Worker) workerLoop(ctx context.Context, workerID int) {
	defer w.wg.Done()

	log.Printf("[Worker %d] Started", workerID)

	for {
		select {
		case <-ctx.Done():
			log.Printf("[Worker %d] Context cancelled, stopping", workerID)
			return
		case <-w.stopCh:
			log.Printf("[Worker %d] Stop signal received, stopping", workerID)
			return
		default:
		}

		// Try to get a job from the queue
		job, err := w.queue.Dequeue(ctx, w.config.PollTimeout)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			log.Printf("[Worker %d] Error dequeuing job: %v", workerID, err)
			time.Sleep(time.Second)
			continue
		}

		if job == nil {
			// No job available, continue polling
			continue
		}

		log.Printf("[Worker %d] Processing job %s", workerID, job.ID)

		// Process the job
		if err := w.processJob(ctx, job); err != nil {
			log.Printf("[Worker %d] Job %s failed: %v", workerID, job.ID, err)

			// Mark job as failed in database
			if dbErr := w.db.FailJob(ctx, job.ID, err.Error()); dbErr != nil {
				log.Printf("[Worker %d] Failed to mark job as failed: %v", workerID, dbErr)
			}

			// Remove from queue (don't requeue failed jobs)
			if qErr := w.queue.Fail(ctx, job.ID, false); qErr != nil {
				log.Printf("[Worker %d] Failed to remove job from queue: %v", workerID, qErr)
			}
		} else {
			log.Printf("[Worker %d] Job %s completed successfully", workerID, job.ID)

			// Mark job as complete in queue
			if qErr := w.queue.Complete(ctx, job.ID); qErr != nil {
				log.Printf("[Worker %d] Failed to complete job in queue: %v", workerID, qErr)
			}
		}
	}
}

// processJob performs the ENF analysis on a single job
func (w *Worker) processJob(ctx context.Context, job *JobMessage) error {
	// Update job status to processing
	if err := w.db.UpdateJobStatus(ctx, job.ID, models.JobStatusProcessing); err != nil {
		return fmt.Errorf("failed to update job status: %w", err)
	}

	// Load audio file
	audioData, err := w.loadAudioFile(job.FilePath)
	if err != nil {
		return fmt.Errorf("failed to load audio: %w", err)
	}

	// Extract ENF trace
	trace, err := w.extractor.ExtractFromAudio(audioData)
	if err != nil {
		return fmt.Errorf("failed to extract ENF: %w", err)
	}

	if len(trace.Frequencies) == 0 {
		return errors.New("no ENF signal detected in audio")
	}

	// Assess trace quality
	quality := enf.AssessQuality(trace, w.extractor.NominalFrequency())
	if quality.SNR < 5 {
		log.Printf("Warning: Low SNR (%.2f dB) for job %s", quality.SNR, job.ID)
	}

	// Store the extracted trace
	if err := w.db.StoreENFTrace(ctx, job.ID, trace, quality.OverallScore); err != nil {
		log.Printf("Warning: Failed to store ENF trace: %v", err)
		// Continue - trace storage is not critical
	}

	// Parse date hint if provided
	var dateHint *time.Time
	if job.DateHint != nil {
		parsed, err := time.Parse(time.RFC3339, *job.DateHint)
		if err == nil {
			dateHint = &parsed
		}
	}

	// Use country-specific matcher if country is specified
	matcher := w.matcher
	if job.Country != "" {
		matcher = w.matcher.WithCountry(job.Country)
	}

	// Find match against reference database
	matchResult, err := matcher.FindMatch(ctx, trace, dateHint)
	if err != nil {
		return fmt.Errorf("failed to find match: %w", err)
	}

	// Convert matcher result to API result
	result := w.convertMatchResult(matchResult, job.Region)

	// Complete the job with results
	if err := w.db.CompleteJob(ctx, job.ID, result); err != nil {
		return fmt.Errorf("failed to complete job: %w", err)
	}

	return nil
}

// loadAudioFile loads and decodes an audio file
func (w *Worker) loadAudioFile(filePath string) (*audio.AudioData, error) {
	ext := strings.ToLower(filepath.Ext(filePath))

	switch ext {
	case ".wav", ".mp3":
		return audio.DecodeFile(filePath)
	default:
		return nil, fmt.Errorf("unsupported audio format: %s", ext)
	}
}

// convertMatchResult converts the internal match result to the API model
func (w *Worker) convertMatchResult(match *enf.MatchResult, region string) *models.MatchResult {
	if match == nil || match.BestMatch.Correlation == 0 {
		return &models.MatchResult{
			Region:     region,
			Confidence: 0,
		}
	}

	result := &models.MatchResult{
		Timestamp:       match.BestMatch.Timestamp,
		Confidence:      match.BestMatch.Confidence,
		CorrelationPeak: match.BestMatch.Correlation,
		Region:          region,
	}

	// Add alternatives
	for _, alt := range match.Alternatives {
		result.Alternatives = append(result.Alternatives, models.AlternativeMatch{
			Timestamp:   alt.Timestamp,
			Confidence:  alt.Confidence,
			Correlation: alt.Correlation,
		})
	}

	return result
}

// RecoverStaleJobs recovers jobs that were left in processing state
// This should be called on worker startup
func (w *Worker) RecoverStaleJobs(ctx context.Context) (int, error) {
	return w.queue.RecoverStaleJobs(ctx)
}

// importWorkerLoop processes ENF data import jobs
func (w *Worker) importWorkerLoop(ctx context.Context) {
	defer w.wg.Done()

	log.Println("[Import Worker] Started")

	for {
		select {
		case <-ctx.Done():
			log.Println("[Import Worker] Context cancelled, stopping")
			return
		case <-w.stopCh:
			log.Println("[Import Worker] Stop signal received, stopping")
			return
		default:
		}

		// Try to get an import job from the queue
		importID, err := w.queue.DequeueImport(ctx, w.config.PollTimeout)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			log.Printf("[Import Worker] Error dequeuing import job: %v", err)
			time.Sleep(time.Second)
			continue
		}

		if importID == nil {
			// No job available, continue polling
			continue
		}

		log.Printf("[Import Worker] Processing import job %s", importID)

		// Process the import job
		if err := w.importer.ImportJob(ctx, *importID); err != nil {
			log.Printf("[Import Worker] Import job %s failed: %v", importID, err)
		} else {
			log.Printf("[Import Worker] Import job %s completed successfully", importID)
		}

		// Remove from processing queue
		if err := w.queue.CompleteImport(ctx, *importID); err != nil {
			log.Printf("[Import Worker] Failed to complete import in queue: %v", err)
		}
	}
}
