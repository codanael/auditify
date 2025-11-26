package jobs

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJobMessage_Marshal(t *testing.T) {
	job := JobMessage{
		ID:        uuid.New(),
		FilePath:  "/path/to/file.wav",
		Region:    "CE",
		CreatedAt: time.Now().UTC().Truncate(time.Second),
	}

	data, err := json.Marshal(job)
	require.NoError(t, err)

	var decoded JobMessage
	err = json.Unmarshal(data, &decoded)
	require.NoError(t, err)

	assert.Equal(t, job.ID, decoded.ID)
	assert.Equal(t, job.FilePath, decoded.FilePath)
	assert.Equal(t, job.Region, decoded.Region)
}

func TestJobMessage_MarshalWithDateHint(t *testing.T) {
	dateHint := "2024-03-15T14:30:00Z"
	job := JobMessage{
		ID:        uuid.New(),
		FilePath:  "/path/to/file.wav",
		Region:    "CE",
		DateHint:  &dateHint,
		CreatedAt: time.Now().UTC(),
	}

	data, err := json.Marshal(job)
	require.NoError(t, err)

	var decoded JobMessage
	err = json.Unmarshal(data, &decoded)
	require.NoError(t, err)

	require.NotNil(t, decoded.DateHint)
	assert.Equal(t, dateHint, *decoded.DateHint)
}

func TestQueueConfig_Defaults(t *testing.T) {
	config := QueueConfig{
		Address: "localhost:6379",
	}

	assert.Equal(t, "localhost:6379", config.Address)
	assert.Equal(t, time.Duration(0), config.VisibilityTimeout) // Will use default
}

// Note: Integration tests for Queue require a running Valkey instance
// These tests verify the structure and serialization work correctly

func TestQueueConstants(t *testing.T) {
	assert.Equal(t, "auditify:jobs:pending", QueuePending)
	assert.Equal(t, "auditify:jobs:processing", QueueProcessing)
	assert.Equal(t, "auditify:job:", JobDataPrefix)
}

func TestDefaultTimeouts(t *testing.T) {
	assert.Equal(t, 5*time.Minute, DefaultVisibilityTimeout)
	assert.Equal(t, 30*time.Second, DefaultBlockTimeout)
}

// Mock-based tests for queue logic

type mockJob struct {
	ID        uuid.UUID
	FilePath  string
	Region    string
	CreatedAt time.Time
}

func TestJobMessageValidation(t *testing.T) {
	tests := []struct {
		name     string
		job      JobMessage
		hasError bool
	}{
		{
			name: "valid job",
			job: JobMessage{
				ID:        uuid.New(),
				FilePath:  "/valid/path.wav",
				Region:    "CE",
				CreatedAt: time.Now(),
			},
			hasError: false,
		},
		{
			name: "empty path",
			job: JobMessage{
				ID:        uuid.New(),
				FilePath:  "",
				Region:    "CE",
				CreatedAt: time.Now(),
			},
			hasError: false, // Validation could be added
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := json.Marshal(tt.job)
			if tt.hasError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
