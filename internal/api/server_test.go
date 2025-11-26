package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/auditify/auditify/pkg/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	gin.SetMode(gin.TestMode)
}

// mockDB implements the database interface for testing
type mockDB struct {
	jobs       map[uuid.UUID]*models.Job
	traces     map[uuid.UUID]*models.ENFTrace
	pingError  error
	createErr  error
	getErr     error
	deleteErr  error
}

func newMockDB() *mockDB {
	return &mockDB{
		jobs:   make(map[uuid.UUID]*models.Job),
		traces: make(map[uuid.UUID]*models.ENFTrace),
	}
}

func (m *mockDB) Ping(_ interface{}) error {
	return m.pingError
}

func (m *mockDB) CreateJob(_ interface{}, job *models.Job) error {
	if m.createErr != nil {
		return m.createErr
	}
	m.jobs[job.ID] = job
	return nil
}

func (m *mockDB) GetJob(_ interface{}, id uuid.UUID) (*models.Job, error) {
	if m.getErr != nil {
		return nil, m.getErr
	}
	job, ok := m.jobs[id]
	if !ok {
		return nil, os.ErrNotExist
	}
	return job, nil
}

func (m *mockDB) DeleteJob(_ interface{}, id uuid.UUID) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	delete(m.jobs, id)
	return nil
}

func (m *mockDB) ListJobs(_ interface{}, status *models.JobStatus, limit, offset int) ([]models.Job, error) {
	var result []models.Job
	for _, job := range m.jobs {
		if status != nil && job.Status != *status {
			continue
		}
		result = append(result, *job)
	}
	if offset >= len(result) {
		return []models.Job{}, nil
	}
	end := offset + limit
	if end > len(result) {
		end = len(result)
	}
	return result[offset:end], nil
}

func (m *mockDB) GetENFTrace(_ interface{}, jobID uuid.UUID) (*models.ENFTrace, error) {
	trace, ok := m.traces[jobID]
	if !ok {
		return nil, os.ErrNotExist
	}
	return trace, nil
}

func (m *mockDB) Close() {}

// mockQueue implements the queue interface for testing
type mockQueue struct {
	jobs         []mockQueueJob
	enqueueErr   error
	pendingLen   int64
	processingLen int64
}

type mockQueueJob struct {
	ID       uuid.UUID
	FilePath string
	Region   string
}

func newMockQueue() *mockQueue {
	return &mockQueue{}
}

func (m *mockQueue) Enqueue(_ interface{}, msg interface{}) error {
	if m.enqueueErr != nil {
		return m.enqueueErr
	}
	return nil
}

func (m *mockQueue) GetQueueLength(_ interface{}) (int64, error) {
	return m.pendingLen, nil
}

func (m *mockQueue) GetProcessingLength(_ interface{}) (int64, error) {
	return m.processingLen, nil
}

func (m *mockQueue) Close() {}

// testServer creates a test server with mocks
type testServer struct {
	server   *Server
	db       *mockDB
	queue    *mockQueue
	uploadDir string
}

func setupTestServer(t *testing.T) *testServer {
	t.Helper()

	uploadDir := t.TempDir()
	db := newMockDB()
	queue := newMockQueue()

	// Create server without actual DB/queue - we'll use direct handler testing
	cfg := &Config{
		Port:        "8080",
		UploadDir:   uploadDir,
		MaxFileSize: 10 * 1024 * 1024, // 10MB
	}

	server := &Server{
		config: cfg,
		router: gin.New(),
		db:     nil, // Will mock in handlers
		queue:  nil,
	}

	return &testServer{
		server:    server,
		db:        db,
		queue:     queue,
		uploadDir: uploadDir,
	}
}

func TestHealthEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	server := &Server{
		config: &Config{},
		router: router,
		db:     nil,
		queue:  nil,
	}
	server.setupRoutes()

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/health", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "ok", response["status"])
}

func TestListRegionsEndpoint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	server := &Server{
		config: &Config{},
		router: router,
		db:     nil,
		queue:  nil,
	}
	server.setupRoutes()

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/regions", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string][]RegionInfo
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)

	regions := response["regions"]
	assert.Len(t, regions, 2)

	// Check CE region
	var ceFound bool
	for _, r := range regions {
		if r.Code == "CE" {
			ceFound = true
			assert.Equal(t, "Continental Europe", r.Name)
			assert.Equal(t, 50, r.Frequency)
		}
	}
	assert.True(t, ceFound, "CE region should be present")
}

func TestIsValidAudioExtension(t *testing.T) {
	tests := []struct {
		ext      string
		expected bool
	}{
		{".wav", true},
		{".mp3", true},
		{".WAV", false}, // Case sensitive
		{".ogg", false},
		{".flac", false},
		{"wav", false}, // Missing dot
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.ext, func(t *testing.T) {
			result := isValidAudioExtension(tt.ext)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestIsValidRegion(t *testing.T) {
	tests := []struct {
		region   string
		expected bool
	}{
		{"CE", true},
		{"GB", true},
		{"US", false},
		{"ce", false}, // Case sensitive
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.region, func(t *testing.T) {
			result := isValidRegion(tt.region)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestIsValidStatus(t *testing.T) {
	tests := []struct {
		status   models.JobStatus
		expected bool
	}{
		{models.JobStatusPending, true},
		{models.JobStatusProcessing, true},
		{models.JobStatusCompleted, true},
		{models.JobStatusFailed, true},
		{"unknown", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			result := isValidStatus(tt.status)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestCreateJobRequest_NoFile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	uploadDir := t.TempDir()
	server := &Server{
		config: &Config{
			UploadDir:   uploadDir,
			MaxFileSize: 10 * 1024 * 1024,
		},
		router: router,
		db:     nil,
		queue:  nil,
	}
	server.setupRoutes()

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/jobs", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "file required", response["error"])
}

func TestCreateJobRequest_InvalidFileType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	uploadDir := t.TempDir()
	server := &Server{
		config: &Config{
			UploadDir:   uploadDir,
			MaxFileSize: 10 * 1024 * 1024,
		},
		router: router,
		db:     nil,
		queue:  nil,
	}
	server.setupRoutes()

	// Create multipart request with invalid file type
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.txt")
	part.Write([]byte("not an audio file"))
	writer.Close()

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/jobs", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "invalid file type", response["error"])
}

func TestCreateJobRequest_InvalidRegion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	uploadDir := t.TempDir()
	server := &Server{
		config: &Config{
			UploadDir:   uploadDir,
			MaxFileSize: 10 * 1024 * 1024,
		},
		router: router,
		db:     nil,
		queue:  nil,
	}
	server.setupRoutes()

	// Create multipart request with invalid region
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.wav")
	part.Write([]byte("fake wav content"))
	writer.WriteField("region", "INVALID")
	writer.Close()

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/jobs", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "invalid region", response["error"])
}

func TestCreateJobRequest_InvalidDateHint(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	uploadDir := t.TempDir()
	server := &Server{
		config: &Config{
			UploadDir:   uploadDir,
			MaxFileSize: 10 * 1024 * 1024,
		},
		router: router,
		db:     nil,
		queue:  nil,
	}
	server.setupRoutes()

	// Create multipart request with invalid date hint
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.wav")
	part.Write([]byte("fake wav content"))
	writer.WriteField("date_hint", "not-a-date")
	writer.Close()

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/api/v1/jobs", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "invalid date_hint", response["error"])
}

func TestGetJob_InvalidID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	server := &Server{
		config: &Config{},
		router: router,
		db:     nil,
		queue:  nil,
	}
	server.setupRoutes()

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/jobs/not-a-uuid", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var response map[string]interface{}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	require.NoError(t, err)
	assert.Equal(t, "invalid job ID", response["error"])
}

func TestJobResponse_JSONSerialization(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	completedAt := now.Add(5 * time.Minute)

	job := JobResponse{
		ID:          uuid.New(),
		Status:      models.JobStatusCompleted,
		Region:      "CE",
		CreatedAt:   now,
		CompletedAt: &completedAt,
		DateHint:    nil,
		Result: &models.MatchResult{
			Timestamp:       now.Add(-24 * time.Hour),
			Confidence:      0.95,
			CorrelationPeak: 0.92,
			Region:          "CE",
		},
	}

	data, err := json.Marshal(job)
	require.NoError(t, err)

	var decoded JobResponse
	err = json.Unmarshal(data, &decoded)
	require.NoError(t, err)

	assert.Equal(t, job.ID, decoded.ID)
	assert.Equal(t, job.Status, decoded.Status)
	assert.Equal(t, job.Region, decoded.Region)
	assert.NotNil(t, decoded.Result)
	assert.InDelta(t, job.Result.Confidence, decoded.Result.Confidence, 0.001)
}

func TestENFTraceResponse_JSONSerialization(t *testing.T) {
	trace := ENFTraceResponse{
		Frequencies: []float64{49.998, 50.001, 49.999, 50.002},
		Timestamps:  []float64{0, 1, 2, 3},
		SampleRate:  1.0,
		Duration:    4.0,
	}

	data, err := json.Marshal(trace)
	require.NoError(t, err)

	var decoded ENFTraceResponse
	err = json.Unmarshal(data, &decoded)
	require.NoError(t, err)

	assert.Equal(t, trace.Frequencies, decoded.Frequencies)
	assert.Equal(t, trace.Timestamps, decoded.Timestamps)
	assert.Equal(t, trace.SampleRate, decoded.SampleRate)
	assert.Equal(t, trace.Duration, decoded.Duration)
}

func TestCreateJobResponse_JSONSerialization(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	hint := now.Add(-24 * time.Hour)

	resp := CreateJobResponse{
		ID:        uuid.New(),
		Status:    models.JobStatusPending,
		Region:    "GB",
		CreatedAt: now,
		DateHint:  &hint,
	}

	data, err := json.Marshal(resp)
	require.NoError(t, err)

	var decoded CreateJobResponse
	err = json.Unmarshal(data, &decoded)
	require.NoError(t, err)

	assert.Equal(t, resp.ID, decoded.ID)
	assert.Equal(t, resp.Status, decoded.Status)
	assert.Equal(t, resp.Region, decoded.Region)
	assert.NotNil(t, decoded.DateHint)
}

func TestRegionInfo_JSONSerialization(t *testing.T) {
	region := RegionInfo{
		Code:        "CE",
		Name:        "Continental Europe",
		Frequency:   50,
		Description: "Test description",
	}

	data, err := json.Marshal(region)
	require.NoError(t, err)

	var decoded RegionInfo
	err = json.Unmarshal(data, &decoded)
	require.NoError(t, err)

	assert.Equal(t, region.Code, decoded.Code)
	assert.Equal(t, region.Name, decoded.Name)
	assert.Equal(t, region.Frequency, decoded.Frequency)
	assert.Equal(t, region.Description, decoded.Description)
}

func TestStatsResponse_JSONSerialization(t *testing.T) {
	stats := StatsResponse{
		PendingJobs:    10,
		ProcessingJobs: 5,
	}

	data, err := json.Marshal(stats)
	require.NoError(t, err)

	var decoded StatsResponse
	err = json.Unmarshal(data, &decoded)
	require.NoError(t, err)

	assert.Equal(t, stats.PendingJobs, decoded.PendingJobs)
	assert.Equal(t, stats.ProcessingJobs, decoded.ProcessingJobs)
}

func TestConfig_Defaults(t *testing.T) {
	cfg := &Config{
		Port:      "8080",
		UploadDir: "/tmp/uploads",
	}

	// MaxFileSize should be 0 until server is created
	assert.Equal(t, int64(0), cfg.MaxFileSize)
}

func TestServerCreation_WithUploadDir(t *testing.T) {
	tmpDir := t.TempDir()
	uploadDir := filepath.Join(tmpDir, "uploads")

	cfg := &Config{
		Port:      "8080",
		UploadDir: uploadDir,
	}

	// Directory shouldn't exist yet
	_, err := os.Stat(uploadDir)
	assert.True(t, os.IsNotExist(err))

	// Creating server should create the directory
	server, err := NewServer(cfg, nil, nil)
	require.NoError(t, err)
	assert.NotNil(t, server)

	// Directory should now exist
	info, err := os.Stat(uploadDir)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

func TestMultipartFileUpload_SavesFile(t *testing.T) {
	gin.SetMode(gin.TestMode)

	uploadDir := t.TempDir()

	// Create a simple handler to test file saving
	router := gin.New()
	router.POST("/upload", func(c *gin.Context) {
		file, header, err := c.Request.FormFile("file")
		if err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		defer file.Close()

		// Save file
		filename := header.Filename
		filePath := filepath.Join(uploadDir, filename)

		dst, err := os.Create(filePath)
		if err != nil {
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}
		defer dst.Close()

		_, err = io.Copy(dst, file)
		if err != nil {
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{"path": filePath})
	})

	// Create test file content
	content := []byte("test audio content")

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.wav")
	part.Write(content)
	writer.Close()

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	// Verify file was saved
	savedPath := filepath.Join(uploadDir, "test.wav")
	savedContent, err := os.ReadFile(savedPath)
	require.NoError(t, err)
	assert.Equal(t, content, savedContent)
}
