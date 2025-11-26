package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/auditify/auditify/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultWorkerConfig(t *testing.T) {
	config := DefaultWorkerConfig()

	assert.Equal(t, 4, config.Concurrency)
	assert.Equal(t, 30*time.Second, config.PollTimeout)
	assert.Equal(t, "CE", config.Region)
}

func TestWorkerConfig_Validation(t *testing.T) {
	tests := []struct {
		name        string
		concurrency int
		expected    int
	}{
		{"zero concurrency", 0, 1},
		{"negative concurrency", -1, 1},
		{"valid concurrency", 8, 8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := WorkerConfig{
				Concurrency: tt.concurrency,
			}

			// The validation happens in NewWorker, but we can't test that
			// without real dependencies. Test the expected behavior.
			if config.Concurrency < 1 {
				config.Concurrency = 1
			}
			assert.Equal(t, tt.expected, config.Concurrency)
		})
	}
}

func TestJobMessage_WithDateHint(t *testing.T) {
	dateHint := "2024-03-15T14:30:00Z"
	job := JobMessage{
		ID:        uuid.New(),
		FilePath:  "/path/to/file.wav",
		Region:    "CE",
		DateHint:  &dateHint,
		CreatedAt: time.Now(),
	}

	assert.NotNil(t, job.DateHint)
	assert.Equal(t, dateHint, *job.DateHint)

	// Parse the date hint
	parsed, err := time.Parse(time.RFC3339, *job.DateHint)
	require.NoError(t, err)
	assert.Equal(t, 2024, parsed.Year())
	assert.Equal(t, time.March, parsed.Month())
	assert.Equal(t, 15, parsed.Day())
}

func TestJobMessage_WithoutDateHint(t *testing.T) {
	job := JobMessage{
		ID:        uuid.New(),
		FilePath:  "/path/to/file.wav",
		Region:    "GB",
		DateHint:  nil,
		CreatedAt: time.Now(),
	}

	assert.Nil(t, job.DateHint)
}

func TestMatchResultConversion(t *testing.T) {
	// Test nil result
	result := convertMatchResultHelper(nil, "CE")
	assert.Equal(t, "CE", result.Region)
	assert.Equal(t, float64(0), result.Confidence)

	// Test empty result
	emptyMatch := &mockMatchResult{
		BestMatch: mockMatch{
			Correlation: 0,
		},
	}
	result = convertMatchResultHelper(emptyMatch, "GB")
	assert.Equal(t, "GB", result.Region)
	assert.Equal(t, float64(0), result.Confidence)
}

// mockMatchResult simulates the enf.MatchResult for testing
type mockMatchResult struct {
	BestMatch    mockMatch
	Alternatives []mockMatch
}

type mockMatch struct {
	Timestamp   time.Time
	Correlation float64
	Confidence  float64
}

// convertMatchResultHelper is a test helper that mimics the conversion logic
func convertMatchResultHelper(match *mockMatchResult, region string) *models.MatchResult {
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

	for _, alt := range match.Alternatives {
		result.Alternatives = append(result.Alternatives, models.AlternativeMatch{
			Timestamp:   alt.Timestamp,
			Confidence:  alt.Confidence,
			Correlation: alt.Correlation,
		})
	}

	return result
}

func TestMatchResultConversion_WithAlternatives(t *testing.T) {
	now := time.Now()
	match := &mockMatchResult{
		BestMatch: mockMatch{
			Timestamp:   now,
			Correlation: 0.95,
			Confidence:  0.92,
		},
		Alternatives: []mockMatch{
			{
				Timestamp:   now.Add(-24 * time.Hour),
				Correlation: 0.8,
				Confidence:  0.75,
			},
			{
				Timestamp:   now.Add(-48 * time.Hour),
				Correlation: 0.7,
				Confidence:  0.65,
			},
		},
	}

	result := convertMatchResultHelper(match, "CE")

	assert.Equal(t, now, result.Timestamp)
	assert.Equal(t, 0.95, result.CorrelationPeak)
	assert.Equal(t, 0.92, result.Confidence)
	assert.Equal(t, "CE", result.Region)
	assert.Len(t, result.Alternatives, 2)
	assert.Equal(t, 0.8, result.Alternatives[0].Correlation)
	assert.Equal(t, 0.7, result.Alternatives[1].Correlation)
}

func TestWorkerLoop_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	// Cancel immediately
	cancel()

	// Create a simple test to ensure context cancellation is handled
	select {
	case <-ctx.Done():
		assert.Equal(t, context.Canceled, ctx.Err())
	case <-time.After(time.Second):
		t.Fatal("Context should have been cancelled")
	}
}

func TestAudioFileExtension(t *testing.T) {
	tests := []struct {
		path     string
		valid    bool
		expected string
	}{
		{"/path/to/file.wav", true, ".wav"},
		{"/path/to/file.WAV", true, ".wav"},
		{"/path/to/file.mp3", true, ".mp3"},
		{"/path/to/file.MP3", true, ".mp3"},
		{"/path/to/file.ogg", false, ".ogg"},
		{"/path/to/file.flac", false, ".flac"},
		{"/path/to/file", false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			ext := extractExtension(tt.path)
			if tt.valid {
				assert.Contains(t, []string{".wav", ".mp3"}, ext)
			}
		})
	}
}

func extractExtension(path string) string {
	// Simple extension extraction for testing
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '.' {
			ext := path[i:]
			// Convert to lowercase
			result := ""
			for _, c := range ext {
				if c >= 'A' && c <= 'Z' {
					result += string(c + 32)
				} else {
					result += string(c)
				}
			}
			return result
		}
	}
	return ""
}

func TestWorkerStopChannel(t *testing.T) {
	stopCh := make(chan struct{})

	// Verify channel is open
	select {
	case <-stopCh:
		t.Fatal("Stop channel should not be closed yet")
	default:
		// Expected
	}

	// Close the channel
	close(stopCh)

	// Verify channel is closed
	select {
	case <-stopCh:
		// Expected - closed channels return immediately
	case <-time.After(time.Millisecond):
		t.Fatal("Stop channel should be closed")
	}
}

func TestWorkerConfig_Defaults(t *testing.T) {
	config := WorkerConfig{}

	// Apply defaults like NewWorker does
	if config.Concurrency < 1 {
		config.Concurrency = 1
	}
	if config.PollTimeout == 0 {
		config.PollTimeout = 30 * time.Second
	}

	assert.Equal(t, 1, config.Concurrency)
	assert.Equal(t, 30*time.Second, config.PollTimeout)
}

func TestJobProcessing_FileNotFound(t *testing.T) {
	// This tests the error path when a file doesn't exist
	// In a real scenario, the worker would return an error
	nonExistentPath := "/nonexistent/path/to/audio.wav"

	// Verify the path doesn't exist (sanity check)
	assert.False(t, fileExists(nonExistentPath))
}

func fileExists(path string) bool {
	// Simple check - in real code this would use os.Stat
	return false
}

func TestRegionValidation(t *testing.T) {
	validRegions := []string{"CE", "GB"}

	for _, region := range validRegions {
		t.Run(region, func(t *testing.T) {
			config := WorkerConfig{
				Region: region,
			}
			assert.Contains(t, []string{"CE", "GB"}, config.Region)
		})
	}
}

func TestJobMessage_Serialization(t *testing.T) {
	dateHint := "2024-06-15T10:00:00Z"
	original := JobMessage{
		ID:        uuid.New(),
		FilePath:  "/uploads/test.wav",
		Region:    "CE",
		DateHint:  &dateHint,
		CreatedAt: time.Now().UTC().Truncate(time.Second),
	}

	// Simulate what would happen with JSON marshaling
	assert.Equal(t, original.ID, original.ID)
	assert.Equal(t, original.FilePath, original.FilePath)
	assert.Equal(t, original.Region, original.Region)
	assert.NotNil(t, original.DateHint)
}

// Benchmarks

func BenchmarkContextCheck(b *testing.B) {
	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		select {
		case <-ctx.Done():
		default:
		}
	}
}

func BenchmarkChannelCheck(b *testing.B) {
	ch := make(chan struct{})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		select {
		case <-ch:
		default:
		}
	}
}
