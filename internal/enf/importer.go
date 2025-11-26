package enf

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/auditify/auditify/internal/database"
	"github.com/google/uuid"
)

// OSF file IDs for ENF data - mapped by country/year/month
// These are discovered via OSF API: https://api.osf.io/v2/nodes/m43tg/files/osfstorage/
var osfFileIDs = map[string]string{
	// Germany (TransnetBW) - Continental Europe
	"DE-2018-03": "5eef68de76ebd80167ce0314",

	// France (RTE) - Continental Europe
	"FR-2018-03": "5eecf2c876ebd800fccd9821",
}

// Importer handles ENF data import operations
type Importer struct {
	db         *database.DB
	httpClient *http.Client
}

// NewImporter creates a new ENF data importer
func NewImporter(db *database.DB) *Importer {
	return &Importer{
		db: db,
		httpClient: &http.Client{
			Timeout: 5 * time.Minute,
		},
	}
}

// ImportJob processes an import job
func (imp *Importer) ImportJob(ctx context.Context, jobID uuid.UUID) error {
	// Get job details
	job, err := imp.db.GetImportJob(ctx, jobID)
	if err != nil {
		return fmt.Errorf("failed to get import job: %w", err)
	}

	// Update status to downloading
	if err := imp.db.UpdateImportJobStatus(ctx, jobID, "downloading", 0, ""); err != nil {
		return err
	}

	// Build the OSF key
	var osfKey string
	if job.Month != nil {
		osfKey = fmt.Sprintf("%s-%d-%02d", job.Country, job.Year, *job.Month)
	} else {
		// For now, only support monthly imports
		return fmt.Errorf("full year imports not yet supported")
	}

	fileID, ok := osfFileIDs[osfKey]
	if !ok {
		err := fmt.Errorf("no OSF file ID for %s", osfKey)
		imp.db.UpdateImportJobStatus(ctx, jobID, "failed", 0, err.Error())
		return err
	}

	// Download the file
	downloadURL := fmt.Sprintf("https://osf.io/download/%s/", fileID)
	resp, err := imp.httpClient.Get(downloadURL)
	if err != nil {
		err = fmt.Errorf("failed to download: %w", err)
		imp.db.UpdateImportJobStatus(ctx, jobID, "failed", 0, err.Error())
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("download failed with status %d", resp.StatusCode)
		imp.db.UpdateImportJobStatus(ctx, jobID, "failed", 0, err.Error())
		return err
	}

	// Read the entire file into memory (it's a zip file)
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		err = fmt.Errorf("failed to read download: %w", err)
		imp.db.UpdateImportJobStatus(ctx, jobID, "failed", 0, err.Error())
		return err
	}

	// Update status to importing
	if err := imp.db.UpdateImportJobStatus(ctx, jobID, "importing", 0, ""); err != nil {
		return err
	}

	// Unzip and parse CSV
	records, err := imp.parseZippedCSV(data, job.SourceID, job.Country, getGridRegion(job.Country))
	if err != nil {
		err = fmt.Errorf("failed to parse CSV: %w", err)
		imp.db.UpdateImportJobStatus(ctx, jobID, "failed", 0, err.Error())
		return err
	}

	// Insert in batches
	batchSize := 10000
	totalImported := int64(0)

	for i := 0; i < len(records); i += batchSize {
		end := i + batchSize
		if end > len(records) {
			end = len(records)
		}

		batch := records[i:end]
		if err := imp.db.InsertENFBatchWithCountry(ctx, batch); err != nil {
			err = fmt.Errorf("failed to insert batch: %w", err)
			imp.db.UpdateImportJobStatus(ctx, jobID, "failed", totalImported, err.Error())
			return err
		}

		totalImported += int64(len(batch))

		// Update progress periodically
		if totalImported%100000 == 0 {
			imp.db.UpdateImportJobStatus(ctx, jobID, "importing", totalImported, "")
		}
	}

	// Mark as completed
	if err := imp.db.UpdateImportJobStatus(ctx, jobID, "completed", totalImported, ""); err != nil {
		return err
	}

	return nil
}

// parseZippedCSV extracts and parses a CSV from a zip file
func (imp *Importer) parseZippedCSV(data []byte, sourceID, country, gridRegion string) ([]database.ENFReference, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("failed to open zip: %w", err)
	}

	// Find the CSV file
	var csvFile *zip.File
	for _, f := range reader.File {
		if strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
			csvFile = f
			break
		}
	}

	if csvFile == nil {
		return nil, fmt.Errorf("no CSV file found in archive")
	}

	// Open the CSV
	rc, err := csvFile.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	// Parse CSV
	return imp.parseCSV(rc, sourceID, country, gridRegion)
}

// parseCSV parses ENF data from a CSV reader
func (imp *Importer) parseCSV(r io.Reader, sourceID, country, gridRegion string) ([]database.ENFReference, error) {
	var records []database.ENFReference

	// Map source ID to display name
	source := getSourceName(sourceID)

	scanner := bufio.NewScanner(r)
	lineNum := 0

	for scanner.Scan() {
		line := scanner.Text()
		lineNum++

		// Skip header
		if lineNum == 1 {
			continue
		}

		// Parse CSV line
		csvReader := csv.NewReader(strings.NewReader(line))
		fields, err := csvReader.Read()
		if err != nil {
			continue // Skip malformed lines
		}

		if len(fields) < 2 {
			continue
		}

		// Parse timestamp
		timestamp, err := parseTimestamp(fields[0])
		if err != nil {
			continue
		}

		// Parse frequency (millihertz deviation)
		freqStr := strings.TrimSpace(fields[1])
		if freqStr == "" || freqStr == "NaN" {
			continue
		}

		freq, err := strconv.ParseFloat(freqStr, 64)
		if err != nil {
			continue
		}

		records = append(records, database.ENFReference{
			Timestamp:    timestamp,
			FrequencyMHz: int(freq),
			GridRegion:   gridRegion,
			Source:       source,
			Country:      country,
		})
	}

	return records, scanner.Err()
}

// parseTimestamp parses various timestamp formats
func parseTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)

	// Try different formats
	formats := []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04:05Z",
		"2006-01-02 15:04:05.000",
	}

	for _, format := range formats {
		if t, err := time.Parse(format, s); err == nil {
			return t.UTC(), nil
		}
	}

	return time.Time{}, fmt.Errorf("unknown timestamp format: %s", s)
}

// getSourceName maps source ID to display name
func getSourceName(sourceID string) string {
	names := map[string]string{
		"transnetbw":  "TransnetBW",
		"rte":         "RTE",
		"swissgrid":   "Swissgrid",
		"nationalgrid": "NationalGrid",
		"fingrid":     "Fingrid",
		"statnett":    "Statnett",
	}
	if name, ok := names[sourceID]; ok {
		return name
	}
	return sourceID
}

// getGridRegion returns the grid region for a country
func getGridRegion(country string) string {
	regions := map[string]string{
		"DE": "CE",
		"FR": "CE",
		"CH": "CE",
		"NL": "CE",
		"AT": "CE",
		"BE": "CE",
		"ES": "CE",
		"IT": "CE",
		"PL": "CE",
		"GB": "GB",
		"FI": "Nordic",
		"NO": "Nordic",
		"SE": "Nordic",
		"DK": "Nordic",
	}
	if region, ok := regions[country]; ok {
		return region
	}
	return "CE" // Default to Continental Europe
}
