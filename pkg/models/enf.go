package models

import "time"

// ENFReference represents a single ENF measurement from the grid
type ENFReference struct {
	ID           int64     `json:"id"`
	Timestamp    time.Time `json:"timestamp"`
	FrequencyMHz int       `json:"frequency_mhz"` // Millihertz deviation from 50Hz (e.g., 44 = 50.044 Hz)
	GridRegion   string    `json:"grid_region"`   // e.g., "CE" for Continental Europe
	Source       string    `json:"source"`        // e.g., "RTE", "TransnetBW"
}

// GridRegion represents supported power grid regions
type GridRegion string

const (
	GridRegionCE GridRegion = "CE" // Continental Europe (50Hz)
	GridRegionGB GridRegion = "GB" // Great Britain (50Hz)
)

// ENFDataSource represents a source for ENF reference data
type ENFDataSource struct {
	Name       string
	Region     GridRegion
	BaseURL    string
	Resolution time.Duration // Time between samples
}

// Common ENF data sources for Continental Europe
var ENFDataSources = []ENFDataSource{
	{
		Name:       "RTE",
		Region:     GridRegionCE,
		BaseURL:    "https://power-grid-frequency.org",
		Resolution: 164 * time.Millisecond,
	},
	{
		Name:       "TransnetBW",
		Region:     GridRegionCE,
		BaseURL:    "https://power-grid-frequency.org",
		Resolution: time.Second,
	},
	{
		Name:       "TenneT",
		Region:     GridRegionCE,
		BaseURL:    "https://www.tennet.eu",
		Resolution: time.Second,
	},
	{
		Name:       "Swissgrid",
		Region:     GridRegionCE,
		BaseURL:    "https://www.swissgrid.ch",
		Resolution: time.Second,
	},
}
