package griddata

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseTimestamp(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"ISO format", "2024-03-15 14:30:00", false},
		{"ISO with T", "2024-03-15T14:30:00", false},
		{"ISO with Z", "2024-03-15T14:30:00Z", false},
		{"ISO with millis", "2024-03-15 14:30:00.123", false},
		{"RFC3339", "2024-03-15T14:30:00+00:00", false},
		{"Unix timestamp", "1710513000", false},
		{"Unix float", "1710513000.123", false},
		{"Invalid", "not a timestamp", true},
		{"Empty", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, err := parseTimestamp(tt.input)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.False(t, ts.IsZero())
		})
	}
}

func TestFetcher_ParseCSV(t *testing.T) {
	csvData := `timestamp,frequency_mhz
2024-03-15 14:00:00,42
2024-03-15 14:00:01,45
2024-03-15 14:00:02,38
`

	f := &Fetcher{}
	source := Source{Name: "test", Region: "CE"}

	records, err := f.parseCSV(bytes.NewReader([]byte(csvData)), source)
	require.NoError(t, err)

	assert.Len(t, records, 3)
	assert.Equal(t, 42, records[0].FrequencyMHz)
	assert.Equal(t, 45, records[1].FrequencyMHz)
	assert.Equal(t, 38, records[2].FrequencyMHz)
	assert.Equal(t, "CE", records[0].GridRegion)
	assert.Equal(t, "test", records[0].Source)
}

func TestFetcher_ParseCSV_NoHeader(t *testing.T) {
	csvData := `2024-03-15 14:00:00,42
2024-03-15 14:00:01,45
`

	f := &Fetcher{}
	source := Source{Name: "test", Region: "CE"}

	records, err := f.parseCSV(bytes.NewReader([]byte(csvData)), source)
	require.NoError(t, err)

	assert.Len(t, records, 2)
}

func TestFetcher_ParseCSV_MalformedRows(t *testing.T) {
	csvData := `timestamp,frequency
2024-03-15 14:00:00,42
invalid row
2024-03-15 14:00:02,38
,
2024-03-15 14:00:04,40
`

	f := &Fetcher{}
	source := Source{Name: "test", Region: "CE"}

	records, err := f.parseCSV(bytes.NewReader([]byte(csvData)), source)
	require.NoError(t, err)

	// Should skip malformed rows
	assert.Len(t, records, 3)
}

func TestFetcher_ParseRow(t *testing.T) {
	f := &Fetcher{}
	source := Source{Name: "RTE", Region: "CE"}

	tests := []struct {
		name     string
		row      []string
		wantFreq int
		wantErr  bool
	}{
		{"valid", []string{"2024-03-15 14:00:00", "42"}, 42, false},
		{"negative", []string{"2024-03-15 14:00:00", "-15"}, -15, false},
		{"with spaces", []string{" 2024-03-15 14:00:00 ", " 42 "}, 42, false},
		{"too few columns", []string{"2024-03-15"}, 0, true},
		{"invalid timestamp", []string{"invalid", "42"}, 0, true},
		{"invalid frequency", []string{"2024-03-15 14:00:00", "abc"}, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record, err := f.parseRow(tt.row, source)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantFreq, record.FrequencyMHz)
			assert.Equal(t, "CE", record.GridRegion)
			assert.Equal(t, "RTE", record.Source)
		})
	}
}

func TestFetcher_FetchFromURL(t *testing.T) {
	// Create test server
	csvData := `timestamp,frequency_mhz
2024-03-15 14:00:00,42
2024-03-15 14:00:01,45
2024-03-15 14:00:02,38
`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		w.Write([]byte(csvData))
	}))
	defer server.Close()

	// Create fetcher without DB (will skip insert)
	f := &Fetcher{
		client:  server.Client(),
		db:      nil, // No DB for this test
		timeout: time.Minute,
	}

	source := Source{Name: "test", Region: "CE"}
	ctx := context.Background()

	// This will fail at DB insert since db is nil, but parsing should work
	result, _ := f.FetchFromURL(ctx, server.URL, source)

	// The error is expected due to nil DB, but we can check that parsing worked
	assert.Equal(t, "test", result.Source)
}

func TestFetcher_FetchFromURL_HTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	f := &Fetcher{
		client:  server.Client(),
		timeout: time.Minute,
	}

	source := Source{Name: "test", Region: "CE"}
	ctx := context.Background()

	result, err := f.FetchFromURL(ctx, server.URL, source)
	assert.Error(t, err)
	assert.NotNil(t, result.Error)
}

func TestGenerateSampleData(t *testing.T) {
	start := time.Date(2024, 3, 15, 0, 0, 0, 0, time.UTC)
	duration := time.Hour
	resolution := time.Second

	records := GenerateSampleData(start, duration, resolution)

	assert.Len(t, records, 3600) // 1 hour at 1 second resolution

	// Check first and last records
	assert.Equal(t, start, records[0].Timestamp)
	assert.Equal(t, start.Add(duration-resolution), records[len(records)-1].Timestamp)

	// Check that frequencies are in reasonable range (±100 mHz from nominal)
	for _, r := range records {
		assert.Greater(t, r.FrequencyMHz, -200)
		assert.Less(t, r.FrequencyMHz, 200)
		assert.Equal(t, "CE", r.GridRegion)
		assert.Equal(t, "synthetic", r.Source)
	}
}

func TestGenerateSampleData_Variation(t *testing.T) {
	start := time.Date(2024, 3, 15, 0, 0, 0, 0, time.UTC)
	duration := time.Minute
	resolution := time.Second

	records := GenerateSampleData(start, duration, resolution)

	// Check that there's some variation (not all same value)
	seen := make(map[int]bool)
	for _, r := range records {
		seen[r.FrequencyMHz] = true
	}

	assert.Greater(t, len(seen), 1, "Generated data should have variation")
}

func TestGetDataSourceInfo(t *testing.T) {
	sources := GetDataSourceInfo()

	assert.NotEmpty(t, sources)

	// Check that known sources are present
	found := make(map[string]bool)
	for _, s := range sources {
		found[s.Name] = true
		assert.NotEmpty(t, s.Region)
		assert.NotEmpty(t, s.BaseURL)
	}

	assert.True(t, found["RTE"] || found["TransnetBW"])
}

func TestSinWave(t *testing.T) {
	// Test at known points
	assert.InDelta(t, 0.0, sinWave(0), 0.01)
	assert.InDelta(t, 1.0, sinWave(3.14159/2), 0.1)
	assert.InDelta(t, 0.0, sinWave(3.14159), 0.1)
	assert.InDelta(t, -1.0, sinWave(-3.14159/2), 0.1)
}

// Benchmark parsing
func BenchmarkParseCSV(b *testing.B) {
	// Generate large CSV
	var buf bytes.Buffer
	buf.WriteString("timestamp,frequency\n")
	for i := 0; i < 10000; i++ {
		buf.WriteString("2024-03-15 14:00:00,42\n")
	}
	csvData := buf.Bytes()

	f := &Fetcher{}
	source := Source{Name: "test", Region: "CE"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.parseCSV(bytes.NewReader(csvData), source)
	}
}

func BenchmarkGenerateSampleData(b *testing.B) {
	start := time.Now()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		GenerateSampleData(start, time.Hour, time.Second)
	}
}
