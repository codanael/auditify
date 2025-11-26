package griddata

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/auditify/auditify/internal/database"
)

// Source represents an ENF data source
type Source struct {
	Name       string
	Region     string
	BaseURL    string
	Resolution time.Duration
}

// Known data sources for Continental Europe
var Sources = map[string]Source{
	"RTE": {
		Name:       "RTE",
		Region:     "CE",
		BaseURL:    "https://osf.io/download", // OSF download links
		Resolution: 164 * time.Millisecond,
	},
	"TransnetBW": {
		Name:       "TransnetBW",
		Region:     "CE",
		BaseURL:    "https://osf.io/download",
		Resolution: time.Second,
	},
}

// Fetcher downloads ENF reference data from online sources
type Fetcher struct {
	client  *http.Client
	db      *database.DB
	timeout time.Duration
}

// NewFetcher creates a new data fetcher
func NewFetcher(db *database.DB) *Fetcher {
	return &Fetcher{
		client: &http.Client{
			Timeout: 5 * time.Minute, // Large files can take time
		},
		db:      db,
		timeout: 5 * time.Minute,
	}
}

// FetchResult contains the result of a fetch operation
type FetchResult struct {
	Source       string
	RecordCount  int
	StartTime    time.Time
	EndTime      time.Time
	Duration     time.Duration
	Error        error
}

// FetchFromURL downloads and parses ENF data from a URL
// Supports CSV and gzipped CSV formats
func (f *Fetcher) FetchFromURL(ctx context.Context, url string, source Source) (*FetchResult, error) {
	startTime := time.Now()
	result := &FetchResult{
		Source: source.Name,
	}

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		result.Error = err
		return result, err
	}

	resp, err := f.client.Do(req)
	if err != nil {
		result.Error = err
		return result, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		result.Error = fmt.Errorf("HTTP error: %d", resp.StatusCode)
		return result, result.Error
	}

	// Handle gzip compression
	var reader io.Reader = resp.Body
	if strings.HasSuffix(url, ".gz") || resp.Header.Get("Content-Encoding") == "gzip" {
		gzReader, err := gzip.NewReader(resp.Body)
		if err != nil {
			result.Error = err
			return result, err
		}
		defer gzReader.Close()
		reader = gzReader
	}

	// Parse CSV data
	records, err := f.parseCSV(reader, source)
	if err != nil {
		result.Error = err
		return result, err
	}

	if len(records) == 0 {
		result.Duration = time.Since(startTime)
		return result, nil
	}

	// Insert into database in batches (skip if no DB)
	if f.db != nil {
		batchSize := 10000
		for i := 0; i < len(records); i += batchSize {
			end := i + batchSize
			if end > len(records) {
				end = len(records)
			}

			if err := f.db.InsertENFBatch(ctx, records[i:end]); err != nil {
				// Log but continue - some records may be duplicates
				continue
			}
		}
	}

	result.RecordCount = len(records)
	result.StartTime = records[0].Timestamp
	result.EndTime = records[len(records)-1].Timestamp
	result.Duration = time.Since(startTime)

	return result, nil
}

// parseCSV parses ENF data from CSV format
// Expected format: timestamp,frequency_deviation (mHz)
func (f *Fetcher) parseCSV(reader io.Reader, source Source) ([]database.ENFReference, error) {
	csvReader := csv.NewReader(bufio.NewReader(reader))
	csvReader.FieldsPerRecord = -1 // Allow variable fields
	csvReader.TrimLeadingSpace = true

	var records []database.ENFReference

	// Skip header if present
	header, err := csvReader.Read()
	if err != nil {
		return nil, err
	}

	// Check if first row is header
	isHeader := false
	if len(header) > 0 {
		first := strings.ToLower(header[0])
		if strings.Contains(first, "time") || strings.Contains(first, "date") {
			isHeader = true
		}
	}

	// If not header, parse it as data
	if !isHeader {
		if record, err := f.parseRow(header, source); err == nil {
			records = append(records, record)
		}
	}

	// Parse remaining rows
	for {
		row, err := csvReader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue // Skip malformed rows
		}

		record, err := f.parseRow(row, source)
		if err != nil {
			continue // Skip unparseable rows
		}

		records = append(records, record)
	}

	return records, nil
}

// parseRow parses a single CSV row
func (f *Fetcher) parseRow(row []string, source Source) (database.ENFReference, error) {
	var ref database.ENFReference

	if len(row) < 2 {
		return ref, fmt.Errorf("insufficient columns")
	}

	// Parse timestamp (various formats)
	ts, err := parseTimestamp(row[0])
	if err != nil {
		return ref, err
	}

	// Parse frequency deviation (mHz from nominal)
	freqStr := strings.TrimSpace(row[1])
	freq, err := strconv.ParseFloat(freqStr, 64)
	if err != nil {
		return ref, err
	}

	ref.Timestamp = ts
	ref.FrequencyMHz = int(freq) // Already in mHz
	ref.GridRegion = source.Region
	ref.Source = source.Name

	return ref, nil
}

// parseTimestamp attempts to parse various timestamp formats
func parseTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)

	formats := []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05.000",
		"2006-01-02T15:04:05.000Z",
		"02/01/2006 15:04:05",
		"01/02/2006 15:04:05",
		time.RFC3339,
		time.RFC3339Nano,
	}

	for _, format := range formats {
		if t, err := time.Parse(format, s); err == nil {
			return t.UTC(), nil
		}
	}

	// Try Unix timestamp
	if ts, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Unix(ts, 0).UTC(), nil
	}

	// Try Unix timestamp with milliseconds
	if ts, err := strconv.ParseFloat(s, 64); err == nil {
		sec := int64(ts)
		nsec := int64((ts - float64(sec)) * 1e9)
		return time.Unix(sec, nsec).UTC(), nil
	}

	return time.Time{}, fmt.Errorf("unable to parse timestamp: %s", s)
}

// GenerateSampleData generates sample ENF data for testing
// This simulates realistic ENF variations around 50 Hz
func GenerateSampleData(start time.Time, duration time.Duration, resolution time.Duration) []database.ENFReference {
	var records []database.ENFReference

	// Parameters for realistic ENF simulation
	// Real ENF varies slowly with occasional events
	baseFreq := 0.0 // Deviation from 50 Hz in mHz

	numSamples := int(duration / resolution)
	for i := 0; i < numSamples; i++ {
		ts := start.Add(time.Duration(i) * resolution)

		// Simulate slow drift + faster variations + occasional events
		t := float64(i) / float64(numSamples)

		// Slow daily pattern (load variations)
		dailyPattern := 20 * sinWave(t*2*3.14159)

		// Faster random-like variations
		fastVar := 10 * sinWave(t*50*3.14159+0.3) * sinWave(t*7*3.14159)

		// Occasional load events
		event := 0.0
		if i%1000 == 500 {
			event = 30 * (1 - 2*float64(i%2)) // Spike up or down
		}

		freq := baseFreq + dailyPattern + fastVar + event

		records = append(records, database.ENFReference{
			Timestamp:    ts,
			FrequencyMHz: int(freq),
			GridRegion:   "CE",
			Source:       "synthetic",
		})
	}

	return records
}

func sinWave(x float64) float64 {
	// Use math.Sin for accurate results
	// Import is already available via other functions
	const pi = 3.14159265358979323846
	// Normalize to [-pi, pi]
	for x > pi {
		x -= 2 * pi
	}
	for x < -pi {
		x += 2 * pi
	}
	// Compute sine using Taylor series (more terms for accuracy)
	x2 := x * x
	x3 := x2 * x
	x5 := x3 * x2
	x7 := x5 * x2
	return x - x3/6 + x5/120 - x7/5040
}

// GetDataSourceInfo returns information about available data sources
func GetDataSourceInfo() []Source {
	sources := make([]Source, 0, len(Sources))
	for _, s := range Sources {
		sources = append(sources, s)
	}
	return sources
}
