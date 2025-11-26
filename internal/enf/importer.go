package enf

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/auditify/auditify/internal/database"
	"github.com/google/uuid"
)

// OSF folder IDs for navigating the data structure
// Root: https://api.osf.io/v2/nodes/m43tg/files/osfstorage/
var osfFolderIDs = map[string]string{
	// Top-level folders
	"Data":                    "5eecddad145b1a010652cf46",
	"Continental Europe":      "5ee77db836a16d00f0e92e87",
	"Nordic Grid":             "5eef6df7145b1a01715301f7",
	"National Grid":           "5ef2564e145b1a026f52dd3a",
	"Independent measurements": "5ef37fe8145b1a02d852dd47",

	// Country folders
	"CE/Germany": "5eece581145b1a010d52ce5c",
	"CE/France":  "5ee77dc144eab500ee5211aa",
	"Nordic/Finland": "5eef6e81145b1a016e530149",
	"GB/UK":      "5ef256de76ebd80150ce7ab5",
}

// Pre-cached OSF file IDs for common datasets (can be expanded)
// Format: country-year-month -> file ID
var osfFileIDs = map[string]string{
	// Germany (TransnetBW) - Continental Europe - 1 second resolution
	"DE-2011-07": "5eece87065982800f1cf2403",
	"DE-2017-01": "5eed010476ebd80111cd6b07",
	"DE-2017-02": "5eed0137145b1a011c52c1cd",
	"DE-2017-03": "5eed0160145b1a011252bdc5",
	"DE-2017-04": "5eed018c145b1a011b52c5e7",
	"DE-2017-05": "5eed01ae145b1a010f52c08c",
	"DE-2017-06": "5eed01ce65982800facf2125",
	"DE-2017-07": "5eed01ef145b1a011252be41",
	"DE-2017-08": "5eed0210145b1a011252be4d",
	"DE-2017-09": "5eed023265982800facf2177",
	"DE-2017-10": "5eed025265982800f6cf2a19",
	"DE-2017-11": "5eed027476ebd80111cd6cb3",
	"DE-2017-12": "5eed029265982800facf21d7",
	"DE-2018-01": "5eef68a3145b1a01765305ba",
	"DE-2018-02": "5eef68bf76ebd80167ce0305",
	"DE-2018-03": "5eef68de76ebd80167ce0314",
	"DE-2018-04": "5eef68fd145b1a016a5305d3",
	"DE-2018-05": "5eef691c145b1a016a5305e5",
	"DE-2018-06": "5eef693b76ebd80169ce0383",
	"DE-2018-07": "5eef6959145b1a0175530614",
	"DE-2018-08": "5eef697a76ebd8016cce0a5c",
	"DE-2018-09": "5eef699a145b1a016d530171",
	"DE-2018-10": "5eef69b876ebd8016dce09b9",
	"DE-2018-11": "5eef69da145b1a016d530185",
	"DE-2018-12": "5eef69f676ebd8016bce082e",
	"DE-2019-01": "5eef6a1876ebd8016ece0c0d",
	"DE-2019-02": "5eef6a37145b1a016e5301d8",
	"DE-2019-03": "5eef6a55145b1a016753066b",
	"DE-2019-04": "5eef6a75145b1a017053082c",
	"DE-2019-05": "5eef6a9476ebd8016bce0871",
	"DE-2019-06": "5eef6ab276ebd8016ece0c47",
	"DE-2019-07": "5eef6ad276ebd8016bce0890",
	"DE-2019-08": "5eef6af1145b1a016a530654",
	"DE-2019-09": "5eef6b11145b1a016d5301bf",
	"DE-2019-10": "5eef6b3076ebd8016dce0a16",
	"DE-2019-11": "5eef6b4f145b1a0175530691",
	"DE-2019-12": "5eef6b6f145b1a016753068a",
	"DE-2020-01": "5eef6c9c145b1a0169530651",
	"DE-2020-02": "5eef6cba145b1a016c530656",
	"DE-2020-03": "5eef6cd976ebd8016cce0b53",

	// France (RTE) - Continental Europe - 10 second resolution
	"FR-2014-10": "5eecf16b145b1a010552ca61",
	"FR-2014-11": "5eecf18065982800f1cf18d0",
	"FR-2014-12": "5eecf19876ebd80101cd7950",
	"FR-2017-01": "5eecf23c65982800f7cf1e1a",
	"FR-2017-02": "5eecf24e145b1a010c52c96e",
	"FR-2017-03": "5eecf26076ebd800f6cd8b1f",
	"FR-2017-04": "5eecf27076ebd80101cd79d7",
	"FR-2017-05": "5eecf28265982800f6cf200a",
	"FR-2017-06": "5eecf29565982800facf1459",
	"FR-2017-07": "5eecf2a6145b1a010752ca03",
	"FR-2017-08": "5eecf2b776ebd800f6cd8b4e",
	"FR-2017-09": "5eecf2c965982800facf1474",
	"FR-2017-10": "5eecf2dc145b1a010752ca22",
	"FR-2017-11": "5eecf2ec65982800f7cf1e4c",
	"FR-2017-12": "5eecf2ff76ebd80101cd7a12",
	"FR-2018-01": "5eecf31376ebd800f6cd8b78",
	"FR-2018-02": "5eecf32576ebd800fccd980e",
	"FR-2018-03": "5eecf33976ebd80101cd7a32",
	"FR-2018-04": "5eecf34b145b1a010c52c9e5",
	"FR-2018-05": "5eecf35e145b1a010d52caba",
	"FR-2018-06": "5eecf37276ebd800fccd9834",
	"FR-2018-07": "5eecf38476ebd80102cd8760",
	"FR-2018-08": "5eecf39665982800f7cf1e88",
	"FR-2018-09": "5eecf3a876ebd80101cd7a5f",
	"FR-2018-10": "5eecf3ba145b1a010c52ca0a",
	"FR-2018-11": "5eecf3cc145b1a010d52cae0",
	"FR-2018-12": "5eecf3de145b1a010652ccf0",
	"FR-2019-01": "5eecf3f065982800f7cf1ead",
	"FR-2019-02": "5eecf40376ebd80101cd7a7e",
	"FR-2019-03": "5eecf41576ebd80101cd7a84",
	"FR-2019-04": "5eecf42765982800facf14e7",
	"FR-2019-05": "5eecf43a145b1a010552cb24",
	"FR-2019-06": "5eecf44c145b1a010d52cb04",
	"FR-2019-07": "5eecf45e65982800facf1505",
	"FR-2019-08": "5eecf47176ebd80101cd7aa6",
	"FR-2019-09": "5eecf48376ebd80102cd87b5",
	"FR-2019-10": "5eecf495145b1a010652cd2f",
	"FR-2019-11": "5eecf4a765982800f6cf20a5",
	"FR-2019-12": "5eecf4b976ebd80101cd7ab8",
	"FR-2020-01": "5eecf4cc145b1a010652cd44",
	"FR-2020-02": "5eecf4de145b1a010652cd4a",
	"FR-2020-03": "5eecf4f065982800f6cf20bc",
	"FR-2020-04": "5eecf50365982800f6cf20c2",
	"FR-2020-05": "5eecf51565982800facf1540",

	// Great Britain (National Grid ESO) - 1 second resolution
	"GB-2014-01": "5ef25b6c145b1a026d52de48",
	"GB-2017-01": "5ef25e5076ebd8014fce79c9",
	"GB-2017-02": "5ef25e6076ebd8014fce79ce",
	"GB-2017-03": "5ef25e7176ebd8014fce79d4",
	"GB-2017-04": "5ef25e8576ebd80150ce7b96",
	"GB-2017-05": "5ef25e9676ebd8014fce79e4",
	"GB-2017-06": "5ef25ea776ebd80150ce7ba3",
	"GB-2017-07": "5ef25eb876ebd8014fce79f4",
	"GB-2017-08": "5ef25eca76ebd8014fce79fd",
	"GB-2017-09": "5ef25edd76ebd80150ce7bb5",
	"GB-2017-10": "5ef25ef176ebd8014fce7a0f",
	"GB-2017-11": "5ef25f0476ebd8014fce7a14",
	"GB-2017-12": "5ef25f1776ebd80150ce7bc5",
	"GB-2018-01": "5ef25f2c76ebd80150ce7bce",
	"GB-2018-02": "5ef25f4276ebd80150ce7bd3",
	"GB-2018-03": "5ef25f5576ebd8014fce7a2d",
	"GB-2018-04": "5ef25f6776ebd8014fce7a32",
	"GB-2018-05": "5ef25f7c76ebd80150ce7be4",
	"GB-2018-06": "5ef25f8e76ebd80150ce7be9",
	"GB-2018-07": "5ef25fa076ebd8014fce7a42",
	"GB-2018-08": "5ef25fb176ebd80150ce7bf8",
	"GB-2018-09": "5ef25fc376ebd80150ce7bfd",
	"GB-2018-10": "5ef25fd776ebd8014fce7a55",
	"GB-2018-11": "5ef25feb76ebd8014fce7a5a",
	"GB-2018-12": "5ef25fff76ebd8014fce7a5f",
	"GB-2019-01": "5ef2601376ebd80150ce7c13",
	"GB-2019-02": "5ef2602576ebd8014fce7a6a",
	"GB-2019-03": "5ef2603776ebd8014fce7a6f",
	"GB-2019-04": "5ef2604976ebd80150ce7c23",
	"GB-2019-05": "5ef2605b76ebd80150ce7c28",
	"GB-2019-06": "5ef2606e76ebd8014fce7a7a",
	"GB-2019-07": "5ef2608176ebd8014fce7a7f",
	"GB-2019-08": "5ef2609376ebd80150ce7c38",
	"GB-2019-09": "5ef260a576ebd8014fce7a8a",
	"GB-2019-10": "5ef260b776ebd8014fce7a8f",
	"GB-2019-11": "5ef260c976ebd80150ce7c48",
	"GB-2019-12": "5ef260dc76ebd8014fce7a9a",

	// Finland (FinGrid) - Nordic Grid - 0.1 second resolution
	"FI-2015-01": "5eef6ecb76ebd8016cce0ade",
	"FI-2017-01": "5eef7158145b1a016c530821",
	"FI-2017-02": "5eef7185145b1a0175530807",
	"FI-2017-03": "5eef71ab145b1a017553080d",
	"FI-2017-04": "5eef71d076ebd8016cce0c76",
	"FI-2017-05": "5eef71f776ebd8016dce0b17",
	"FI-2017-06": "5eef7221145b1a0175530831",
	"FI-2017-07": "5eef724a145b1a016c53084f",
	"FI-2017-08": "5eef7274145b1a016a530756",
	"FI-2017-09": "5eef729f145b1a0175530855",
	"FI-2017-10": "5eef72cb76ebd8016cce0cb4",
	"FI-2017-11": "5eef72f976ebd8016cce0cc0",
	"FI-2017-12": "5eef7329145b1a016a53076c",
	"FI-2018-01": "5eef7355145b1a0171530890",
	"FI-2018-02": "5eef737f145b1a016a530778",
	"FI-2018-03": "5eef73a9145b1a016e530310",
	"FI-2018-04": "5eef73d376ebd8016ece0d97",
	"FI-2018-05": "5eef73fe76ebd8016bce0a1c",
	"FI-2018-06": "5eef742876ebd8016bce0a28",
	"FI-2018-07": "5eef7455145b1a01715308c4",
	"FI-2018-08": "5eef748376ebd8016bce0a38",
	"FI-2018-09": "5eef74b1145b1a0172530a06",
	"FI-2018-10": "5eef74de145b1a016c5308a0",
	"FI-2018-11": "5eef750a76ebd8016cce0d38",
	"FI-2018-12": "5eef7538145b1a01755308f7",
	"FI-2019-01": "5eef756576ebd8016ece0df3",
	"FI-2019-02": "5eef759476ebd8016ece0dfc",
	"FI-2019-03": "5eef75c2145b1a016753089e",
	"FI-2019-04": "5eef75f076ebd8016dce0bc7",
	"FI-2019-05": "5eef761f145b1a016e530378",
	"FI-2019-06": "5eef764f145b1a0172530a40",
	"FI-2019-07": "5eef767f145b1a01715308f2",
	"FI-2019-08": "5eef76af76ebd8016bce0aa2",
	"FI-2019-09": "5eef76de145b1a016d5302c8",
	"FI-2019-10": "5eef770f145b1a016d5302ce",
	"FI-2019-11": "5eef7740145b1a016c5308e6",
	"FI-2019-12": "5eef777176ebd8016cce0dae",
}

// OSF year folder IDs for each country (used to navigate the folder structure)
var osfYearFolderIDs = map[string]map[int]string{
	"DE": {
		2011: "5eece6ec145b1a010c52cc0f",
		2012: "5eece6ee65982800fbcf18e8",
		2013: "5eece6ef76ebd800fccd8780",
		2014: "5eece6f176ebd80102cd8a63",
		2015: "5eece6f2145b1a010c52cc12",
		2016: "5eece6f476ebd80101cd7e15",
		2017: "5eece6f576ebd80102cd8a6d",
		2018: "5eece6f765982800fbcf18fb",
		2019: "5eece6f976ebd800fccd8789",
		2020: "5eef6c6d145b1a016953161d",
	},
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

	if job.Month == nil {
		return fmt.Errorf("full year imports not yet supported")
	}

	// Find download URL dynamically from OSF API
	downloadURL, err := imp.findOSFDownloadURL(job.Country, job.Year, *job.Month)
	if err != nil {
		imp.db.UpdateImportJobStatus(ctx, jobID, "failed", 0, err.Error())
		return err
	}

	// Download the file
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
		"IE": "GB", // Ireland is synchronously connected to GB grid
		"FI": "Nordic",
		"NO": "Nordic",
		"SE": "Nordic",
		"DK": "Nordic", // Denmark has both CE and Nordic connections
	}
	if region, ok := regions[country]; ok {
		return region
	}
	return "CE" // Default to Continental Europe
}

// GetAvailableDatasets returns a list of available OSF datasets
func GetAvailableDatasets() []string {
	datasets := make([]string, 0, len(osfFileIDs))
	for key := range osfFileIDs {
		datasets = append(datasets, key)
	}
	return datasets
}

// osfFolderResponse represents the OSF API response for folder listings
type osfFolderResponse struct {
	Data []struct {
		ID         string `json:"id"`
		Attributes struct {
			Name string `json:"name"`
		} `json:"attributes"`
		Links struct {
			Download string `json:"download"`
		} `json:"links"`
	} `json:"data"`
}

// findOSFDownloadURL dynamically looks up the download URL from OSF API
func (imp *Importer) findOSFDownloadURL(country string, year, month int) (string, error) {
	// Get the year folder ID for this country
	yearFolders, ok := osfYearFolderIDs[country]
	if !ok {
		return "", fmt.Errorf("no OSF folder mapping for country %s", country)
	}

	yearFolderID, ok := yearFolders[year]
	if !ok {
		return "", fmt.Errorf("no OSF folder for %s year %d", country, year)
	}

	// List the year folder contents to find the month folder
	monthFolderURL := fmt.Sprintf("https://api.osf.io/v2/nodes/m43tg/files/osfstorage/%s/", yearFolderID)
	resp, err := imp.httpClient.Get(monthFolderURL)
	if err != nil {
		return "", fmt.Errorf("failed to list year folder: %w", err)
	}
	defer resp.Body.Close()

	var yearContents osfFolderResponse
	if err := decodeJSON(resp.Body, &yearContents); err != nil {
		return "", fmt.Errorf("failed to parse year folder response: %w", err)
	}

	// Find the month folder (format: "01", "02", etc.)
	monthStr := fmt.Sprintf("%02d", month)
	var monthFolderID string
	for _, item := range yearContents.Data {
		if item.Attributes.Name == monthStr {
			monthFolderID = item.ID
			break
		}
	}

	if monthFolderID == "" {
		return "", fmt.Errorf("no folder found for %s-%d-%02d", country, year, month)
	}

	// List the month folder contents to find the CSV zip file
	fileListURL := fmt.Sprintf("https://api.osf.io/v2/nodes/m43tg/files/osfstorage/%s/", monthFolderID)
	resp2, err := imp.httpClient.Get(fileListURL)
	if err != nil {
		return "", fmt.Errorf("failed to list month folder: %w", err)
	}
	defer resp2.Body.Close()

	var monthContents osfFolderResponse
	if err := decodeJSON(resp2.Body, &monthContents); err != nil {
		return "", fmt.Errorf("failed to parse month folder response: %w", err)
	}

	// Find the CSV zip file
	for _, item := range monthContents.Data {
		if strings.HasSuffix(strings.ToLower(item.Attributes.Name), ".csv.zip") {
			if item.Links.Download != "" {
				return item.Links.Download, nil
			}
		}
	}

	return "", fmt.Errorf("no CSV zip file found for %s-%d-%02d", country, year, month)
}

// decodeJSON decodes JSON from a reader
func decodeJSON(r io.Reader, v interface{}) error {
	decoder := json.NewDecoder(r)
	return decoder.Decode(v)
}
