package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/auditify/auditify/internal/database"
	"github.com/auditify/auditify/internal/jobs"
	"github.com/auditify/auditify/pkg/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Config holds the API server configuration
type Config struct {
	Port        string
	UploadDir   string
	MaxFileSize int64 // Maximum upload size in bytes
}

// Server represents the API server
type Server struct {
	config *Config
	router *gin.Engine
	db     *database.DB
	queue  *jobs.Queue
}

// NewServer creates a new API server instance
func NewServer(cfg *Config, db *database.DB, queue *jobs.Queue) (*Server, error) {
	if cfg.MaxFileSize == 0 {
		cfg.MaxFileSize = 100 * 1024 * 1024 // 100MB default
	}

	// Ensure upload directory exists
	if err := os.MkdirAll(cfg.UploadDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create upload directory: %w", err)
	}

	s := &Server{
		config: cfg,
		router: gin.Default(),
		db:     db,
		queue:  queue,
	}

	s.setupRoutes()

	return s, nil
}

// Router returns the gin router
func (s *Server) Router() *gin.Engine {
	return s.router
}

// Run starts the HTTP server
func (s *Server) Run() error {
	return s.router.Run(":" + s.config.Port)
}

// Close releases server resources
func (s *Server) Close() error {
	if s.queue != nil {
		s.queue.Close()
	}
	if s.db != nil {
		s.db.Close()
	}
	return nil
}

func (s *Server) setupRoutes() {
	// Set max multipart memory
	s.router.MaxMultipartMemory = s.config.MaxFileSize

	// Health check
	s.router.GET("/health", s.handleHealth)

	// API v1 routes
	v1 := s.router.Group("/api/v1")
	{
		// Jobs endpoints
		v1.POST("/jobs", s.handleCreateJob)
		v1.GET("/jobs", s.handleListJobs)
		v1.GET("/jobs/:id", s.handleGetJob)
		v1.GET("/jobs/:id/enf", s.handleGetJobENF)
		v1.DELETE("/jobs/:id", s.handleDeleteJob)

		// Info endpoints
		v1.GET("/regions", s.handleListRegions)
		v1.GET("/stats", s.handleGetStats)
	}
}

// handleHealth returns server health status
func (s *Server) handleHealth(c *gin.Context) {
	status := gin.H{
		"status":    "ok",
		"timestamp": time.Now().UTC(),
	}

	// Check database connection
	if s.db != nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := s.db.Ping(ctx); err != nil {
			status["database"] = "error"
			status["status"] = "degraded"
		} else {
			status["database"] = "ok"
		}
	}

	// Check queue connection
	if s.queue != nil {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if _, err := s.queue.GetQueueLength(ctx); err != nil {
			status["queue"] = "error"
			status["status"] = "degraded"
		} else {
			status["queue"] = "ok"
		}
	}

	c.JSON(http.StatusOK, status)
}

// CreateJobRequest represents the request body for creating a job
type CreateJobRequest struct {
	Region   string  `form:"region"`    // Grid region (CE, GB)
	DateHint *string `form:"date_hint"` // Optional date hint in RFC3339 format
}

// CreateJobResponse represents the response after creating a job
type CreateJobResponse struct {
	ID        uuid.UUID         `json:"id"`
	Status    models.JobStatus  `json:"status"`
	Region    string            `json:"region"`
	CreatedAt time.Time         `json:"created_at"`
	DateHint  *time.Time        `json:"date_hint,omitempty"`
}

// handleCreateJob handles POST /api/v1/jobs
func (s *Server) handleCreateJob(c *gin.Context) {
	// Parse multipart form
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "file required",
			"details": "Please upload an audio file using the 'file' field",
		})
		return
	}
	defer file.Close()

	// Validate file size
	if header.Size > s.config.MaxFileSize {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "file too large",
			"details": fmt.Sprintf("Maximum file size is %d bytes", s.config.MaxFileSize),
		})
		return
	}

	// Validate file extension
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if !isValidAudioExtension(ext) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "invalid file type",
			"details": "Supported formats: .wav, .mp3",
		})
		return
	}

	// Parse optional parameters
	region := c.DefaultPostForm("region", "CE")
	if !isValidRegion(region) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "invalid region",
			"details": "Supported regions: CE (Continental Europe), GB (Great Britain)",
		})
		return
	}

	var dateHint *time.Time
	if hint := c.PostForm("date_hint"); hint != "" {
		parsed, err := time.Parse(time.RFC3339, hint)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error":   "invalid date_hint",
				"details": "Date hint must be in RFC3339 format (e.g., 2024-03-15T14:30:00Z)",
			})
			return
		}
		dateHint = &parsed
	}

	// Generate job ID and save file
	jobID := uuid.New()
	filename := fmt.Sprintf("%s%s", jobID.String(), ext)
	filePath := filepath.Join(s.config.UploadDir, filename)

	// Create destination file
	dst, err := os.Create(filePath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to save file",
		})
		return
	}
	defer dst.Close()

	// Copy file contents
	if _, err := io.Copy(dst, file); err != nil {
		os.Remove(filePath)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to save file",
		})
		return
	}

	// Create job record
	job := &models.Job{
		ID:        jobID,
		Status:    models.JobStatusPending,
		FilePath:  filePath,
		Region:    region,
		DateHint:  dateHint,
		CreatedAt: time.Now().UTC(),
	}

	ctx := c.Request.Context()

	// Save to database
	if err := s.db.CreateJob(ctx, job); err != nil {
		os.Remove(filePath)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to create job",
		})
		return
	}

	// Enqueue job for processing
	var dateHintStr *string
	if dateHint != nil {
		s := dateHint.Format(time.RFC3339)
		dateHintStr = &s
	}

	queueMsg := jobs.JobMessage{
		ID:        jobID,
		FilePath:  filePath,
		Region:    region,
		DateHint:  dateHintStr,
		CreatedAt: job.CreatedAt,
	}

	if err := s.queue.Enqueue(ctx, queueMsg); err != nil {
		// Don't delete the job - it can be retried
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to queue job",
		})
		return
	}

	c.JSON(http.StatusAccepted, CreateJobResponse{
		ID:        job.ID,
		Status:    job.Status,
		Region:    job.Region,
		CreatedAt: job.CreatedAt,
		DateHint:  job.DateHint,
	})
}

// JobResponse represents a job in API responses
type JobResponse struct {
	ID          uuid.UUID           `json:"id"`
	Status      models.JobStatus    `json:"status"`
	Region      string              `json:"region"`
	CreatedAt   time.Time           `json:"created_at"`
	CompletedAt *time.Time          `json:"completed_at,omitempty"`
	DateHint    *time.Time          `json:"date_hint,omitempty"`
	Result      *models.MatchResult `json:"result,omitempty"`
	Error       string              `json:"error,omitempty"`
}

// handleGetJob handles GET /api/v1/jobs/:id
func (s *Server) handleGetJob(c *gin.Context) {
	idStr := c.Param("id")
	jobID, err := uuid.Parse(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid job ID",
		})
		return
	}

	job, err := s.db.GetJob(c.Request.Context(), jobID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "job not found",
		})
		return
	}

	c.JSON(http.StatusOK, JobResponse{
		ID:          job.ID,
		Status:      job.Status,
		Region:      job.Region,
		CreatedAt:   job.CreatedAt,
		CompletedAt: job.CompletedAt,
		DateHint:    job.DateHint,
		Result:      job.Result,
		Error:       job.Error,
	})
}

// handleListJobs handles GET /api/v1/jobs
func (s *Server) handleListJobs(c *gin.Context) {
	// Parse query parameters
	limit := 20
	offset := 0

	if l := c.Query("limit"); l != "" {
		if _, err := fmt.Sscanf(l, "%d", &limit); err != nil || limit < 1 || limit > 100 {
			limit = 20
		}
	}
	if o := c.Query("offset"); o != "" {
		if _, err := fmt.Sscanf(o, "%d", &offset); err != nil || offset < 0 {
			offset = 0
		}
	}

	var statusFilter *models.JobStatus
	if status := c.Query("status"); status != "" {
		s := models.JobStatus(status)
		if isValidStatus(s) {
			statusFilter = &s
		}
	}

	jobs, err := s.db.ListJobs(c.Request.Context(), statusFilter, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to list jobs",
		})
		return
	}

	// Convert to response format
	response := make([]JobResponse, len(jobs))
	for i, job := range jobs {
		response[i] = JobResponse{
			ID:          job.ID,
			Status:      job.Status,
			Region:      job.Region,
			CreatedAt:   job.CreatedAt,
			CompletedAt: job.CompletedAt,
			DateHint:    job.DateHint,
			Result:      job.Result,
			Error:       job.Error,
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"jobs":   response,
		"limit":  limit,
		"offset": offset,
	})
}

// ENFTraceResponse represents an ENF trace in API responses
type ENFTraceResponse struct {
	Frequencies []float64 `json:"frequencies"`
	Timestamps  []float64 `json:"timestamps"`
	SampleRate  float64   `json:"sample_rate"`
	Duration    float64   `json:"duration"`
}

// handleGetJobENF handles GET /api/v1/jobs/:id/enf
func (s *Server) handleGetJobENF(c *gin.Context) {
	idStr := c.Param("id")
	jobID, err := uuid.Parse(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid job ID",
		})
		return
	}

	// Check job exists
	job, err := s.db.GetJob(c.Request.Context(), jobID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "job not found",
		})
		return
	}

	// Only return ENF trace for completed jobs
	if job.Status != models.JobStatusCompleted {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "job not completed",
			"details": fmt.Sprintf("Job status is '%s'", job.Status),
		})
		return
	}

	// Get ENF trace
	trace, err := s.db.GetENFTrace(c.Request.Context(), jobID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "ENF trace not found",
		})
		return
	}

	c.JSON(http.StatusOK, ENFTraceResponse{
		Frequencies: trace.Frequencies,
		Timestamps:  trace.Timestamps,
		SampleRate:  trace.SampleRate,
		Duration:    trace.Duration,
	})
}

// handleDeleteJob handles DELETE /api/v1/jobs/:id
func (s *Server) handleDeleteJob(c *gin.Context) {
	idStr := c.Param("id")
	jobID, err := uuid.Parse(idStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "invalid job ID",
		})
		return
	}

	ctx := c.Request.Context()

	// Get job to find file path
	job, err := s.db.GetJob(ctx, jobID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error": "job not found",
		})
		return
	}

	// Delete from database
	if err := s.db.DeleteJob(ctx, jobID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "failed to delete job",
		})
		return
	}

	// Remove uploaded file (best effort)
	os.Remove(job.FilePath)

	c.JSON(http.StatusOK, gin.H{
		"message": "job deleted",
		"id":      jobID,
	})
}

// RegionInfo represents information about a grid region
type RegionInfo struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Frequency   int    `json:"frequency_hz"`
	Description string `json:"description"`
}

// handleListRegions handles GET /api/v1/regions
func (s *Server) handleListRegions(c *gin.Context) {
	regions := []RegionInfo{
		{
			Code:        "CE",
			Name:        "Continental Europe",
			Frequency:   50,
			Description: "Continental European Synchronous Area (ENTSO-E CE)",
		},
		{
			Code:        "GB",
			Name:        "Great Britain",
			Frequency:   50,
			Description: "Great Britain power grid",
		},
	}

	c.JSON(http.StatusOK, gin.H{
		"regions": regions,
	})
}

// StatsResponse represents queue statistics
type StatsResponse struct {
	PendingJobs    int64 `json:"pending_jobs"`
	ProcessingJobs int64 `json:"processing_jobs"`
}

// handleGetStats handles GET /api/v1/stats
func (s *Server) handleGetStats(c *gin.Context) {
	ctx := c.Request.Context()

	pending, err := s.queue.GetQueueLength(ctx)
	if err != nil {
		pending = -1
	}

	processing, err := s.queue.GetProcessingLength(ctx)
	if err != nil {
		processing = -1
	}

	c.JSON(http.StatusOK, StatsResponse{
		PendingJobs:    pending,
		ProcessingJobs: processing,
	})
}

// Helper functions

func isValidAudioExtension(ext string) bool {
	validExts := []string{".wav", ".mp3"}
	for _, v := range validExts {
		if ext == v {
			return true
		}
	}
	return false
}

func isValidRegion(region string) bool {
	validRegions := []string{"CE", "GB"}
	for _, v := range validRegions {
		if region == v {
			return true
		}
	}
	return false
}

func isValidStatus(status models.JobStatus) bool {
	validStatuses := []models.JobStatus{
		models.JobStatusPending,
		models.JobStatusProcessing,
		models.JobStatusCompleted,
		models.JobStatusFailed,
	}
	for _, v := range validStatuses {
		if status == v {
			return true
		}
	}
	return false
}
