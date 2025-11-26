package enf

import (
	"context"
	"errors"
	"log"
	"math"
	"sort"
	"time"

	"github.com/auditify/auditify/internal/database"
	"github.com/auditify/auditify/pkg/models"
)

// MatchConfig holds configuration for ENF matching
type MatchConfig struct {
	Region           string        // Grid region to search ("CE", "GB")
	Country          string        // Country filter (optional, e.g., "FR", "DE")
	SearchWindow     time.Duration // Time window to search (default: 1 year)
	MinCorrelation   float64       // Minimum correlation to consider a match
	MaxAlternatives  int           // Maximum number of alternative matches to return
	CoarseResolution time.Duration // Resolution for coarse search
	FineResolution   time.Duration // Resolution for fine search
}

// DefaultMatchConfig returns default matching configuration
func DefaultMatchConfig() MatchConfig {
	return MatchConfig{
		Region:           "CE",
		SearchWindow:     365 * 24 * time.Hour, // 1 year
		MinCorrelation:   0.4,                  // Lowered to catch more candidates
		MaxAlternatives:  5,
		CoarseResolution: 15 * time.Minute, // Finer coarse resolution
		FineResolution:   time.Second,
	}
}

// Matcher performs ENF matching against reference database
type Matcher struct {
	db     *database.DB
	config MatchConfig
}

// NewMatcher creates a new ENF matcher
func NewMatcher(db *database.DB, config MatchConfig) *Matcher {
	return &Matcher{
		db:     db,
		config: config,
	}
}

// WithCountry returns a new matcher with the country filter set
func (m *Matcher) WithCountry(country string) *Matcher {
	newConfig := m.config
	newConfig.Country = country
	return &Matcher{
		db:     m.db,
		config: newConfig,
	}
}

// MatchResult contains the result of an ENF match operation
type MatchResult struct {
	BestMatch     Match
	Alternatives  []Match
	SearchedFrom  time.Time
	SearchedTo    time.Time
	Duration      time.Duration
}

// Match represents a single match candidate
type Match struct {
	Timestamp   time.Time
	Correlation float64
	Confidence  float64
}

// FindMatch finds the best matching timestamp for an extracted ENF trace
func (m *Matcher) FindMatch(ctx context.Context, trace *models.ENFTrace, hint *time.Time) (*MatchResult, error) {
	if trace == nil || len(trace.Frequencies) == 0 {
		return nil, errors.New("empty ENF trace")
	}

	startTime := time.Now()

	// Determine search range
	var searchStart, searchEnd time.Time
	if hint != nil {
		// Search around the hint
		searchStart = hint.Add(-7 * 24 * time.Hour) // 1 week before
		searchEnd = hint.Add(7 * 24 * time.Hour)    // 1 week after
	} else {
		// Search full window
		searchEnd = time.Now()
		searchStart = searchEnd.Add(-m.config.SearchWindow)
	}

	// Normalize the extracted trace
	normalizedTrace := NormalizeTrace(trace)

	// Phase 1: Coarse search
	coarseCandidates, err := m.coarseSearch(ctx, normalizedTrace, searchStart, searchEnd)
	if err != nil {
		return nil, err
	}

	if len(coarseCandidates) == 0 {
		return &MatchResult{
			SearchedFrom: searchStart,
			SearchedTo:   searchEnd,
			Duration:     time.Since(startTime),
		}, nil
	}

	// Phase 2: Fine search around best candidates
	fineCandidates, err := m.fineSearch(ctx, normalizedTrace, coarseCandidates)
	if err != nil {
		return nil, err
	}

	// Sort by correlation (descending)
	sort.Slice(fineCandidates, func(i, j int) bool {
		return fineCandidates[i].Correlation > fineCandidates[j].Correlation
	})

	// Build result
	result := &MatchResult{
		SearchedFrom: searchStart,
		SearchedTo:   searchEnd,
		Duration:     time.Since(startTime),
	}

	if len(fineCandidates) > 0 {
		result.BestMatch = fineCandidates[0]
		result.BestMatch.Confidence = calculateConfidence(fineCandidates)

		// Add alternatives
		maxAlt := m.config.MaxAlternatives
		if maxAlt > len(fineCandidates)-1 {
			maxAlt = len(fineCandidates) - 1
		}
		for i := 1; i <= maxAlt; i++ {
			result.Alternatives = append(result.Alternatives, fineCandidates[i])
		}
	}

	return result, nil
}

// coarseSearch performs initial search at coarse resolution
func (m *Matcher) coarseSearch(ctx context.Context, trace *models.ENFTrace, start, end time.Time) ([]Match, error) {
	var candidates []Match

	// Get reference data (filtered by country if specified)
	var refs []database.ENFReference
	var err error
	if m.config.Country != "" {
		refs, err = m.db.GetENFRangeByCountry(ctx, m.config.Region, m.config.Country, start, end)
	} else {
		refs, err = m.db.GetENFRange(ctx, m.config.Region, start, end)
	}
	if err != nil {
		return nil, err
	}

	if len(refs) == 0 {
		return nil, nil
	}

	// Debug logging
	log.Printf("[Matcher] Coarse search: %d ref points, %d trace points, range %s to %s",
		len(refs), len(trace.Frequencies), start.Format(time.RFC3339), end.Format(time.RFC3339))

	// Build reference signal
	refSignal := make([]float64, len(refs))
	refTimes := make([]time.Time, len(refs))
	for i, ref := range refs {
		refSignal[i] = float64(ref.FrequencyMHz)
		refTimes[i] = ref.Timestamp
	}

	// Normalize reference
	normalizeSlice(refSignal)

	// Calculate step size based on trace length and reference resolution
	traceLen := len(trace.Frequencies)
	if traceLen == 0 {
		return nil, nil
	}

	// Sliding window correlation
	step := int(m.config.CoarseResolution.Seconds()) // 1 hour steps
	if step < 1 {
		step = 1
	}

	for i := 0; i < len(refSignal)-traceLen; i += step {
		// Extract window from reference
		window := refSignal[i : i+traceLen]

		// Calculate correlation
		corr := pearsonCorrelation(trace.Frequencies, window)

		if corr >= m.config.MinCorrelation {
			candidates = append(candidates, Match{
				Timestamp:   refTimes[i],
				Correlation: corr,
			})
		}
	}

	// Keep top candidates
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].Correlation > candidates[j].Correlation
	})

	maxCandidates := 20
	if len(candidates) > maxCandidates {
		candidates = candidates[:maxCandidates]
	}

	log.Printf("[Matcher] Coarse search found %d candidates above threshold %.2f", len(candidates), m.config.MinCorrelation)
	if len(candidates) > 0 {
		log.Printf("[Matcher] Best coarse candidate: corr=%.4f at %s", candidates[0].Correlation, candidates[0].Timestamp.Format(time.RFC3339))
	}

	return candidates, nil
}

// fineSearch refines matches at fine resolution
func (m *Matcher) fineSearch(ctx context.Context, trace *models.ENFTrace, coarse []Match) ([]Match, error) {
	var refined []Match

	for _, candidate := range coarse {
		// Search window around coarse match
		windowStart := candidate.Timestamp.Add(-m.config.CoarseResolution)
		windowEnd := candidate.Timestamp.Add(m.config.CoarseResolution)

		// Get fine-resolution reference data (filtered by country if specified)
		var refs []database.ENFReference
		var err error
		if m.config.Country != "" {
			refs, err = m.db.GetENFRangeByCountry(ctx, m.config.Region, m.config.Country, windowStart, windowEnd)
		} else {
			refs, err = m.db.GetENFRange(ctx, m.config.Region, windowStart, windowEnd)
		}
		if err != nil {
			continue
		}

		if len(refs) < len(trace.Frequencies) {
			continue
		}

		// Build reference signal
		refSignal := make([]float64, len(refs))
		refTimes := make([]time.Time, len(refs))
		for i, ref := range refs {
			refSignal[i] = float64(ref.FrequencyMHz)
			refTimes[i] = ref.Timestamp
		}

		normalizeSlice(refSignal)

		// Fine sliding window
		traceLen := len(trace.Frequencies)
		bestCorr := -1.0
		var bestTime time.Time

		for i := 0; i <= len(refSignal)-traceLen; i++ {
			window := refSignal[i : i+traceLen]
			corr := pearsonCorrelation(trace.Frequencies, window)

			if corr > bestCorr {
				bestCorr = corr
				bestTime = refTimes[i]
			}
		}

		if bestCorr >= m.config.MinCorrelation {
			refined = append(refined, Match{
				Timestamp:   bestTime,
				Correlation: bestCorr,
			})
		}
	}

	return refined, nil
}

// pearsonCorrelation calculates Pearson correlation coefficient
func pearsonCorrelation(x, y []float64) float64 {
	n := len(x)
	if n != len(y) || n == 0 {
		return 0
	}

	var sumX, sumY, sumXY, sumX2, sumY2 float64
	for i := 0; i < n; i++ {
		sumX += x[i]
		sumY += y[i]
		sumXY += x[i] * y[i]
		sumX2 += x[i] * x[i]
		sumY2 += y[i] * y[i]
	}

	nf := float64(n)
	num := sumXY - (sumX*sumY)/nf
	den := math.Sqrt((sumX2 - sumX*sumX/nf) * (sumY2 - sumY*sumY/nf))

	if den == 0 {
		return 0
	}

	return num / den
}

// normalizeSlice normalizes a slice to zero mean and unit variance
func normalizeSlice(s []float64) {
	if len(s) == 0 {
		return
	}

	// Calculate mean
	var sum float64
	for _, v := range s {
		sum += v
	}
	mean := sum / float64(len(s))

	// Calculate std
	var sumSq float64
	for _, v := range s {
		diff := v - mean
		sumSq += diff * diff
	}
	std := math.Sqrt(sumSq / float64(len(s)))

	if std == 0 {
		std = 1
	}

	// Normalize in place
	for i := range s {
		s[i] = (s[i] - mean) / std
	}
}

// calculateConfidence calculates confidence based on match quality
func calculateConfidence(matches []Match) float64 {
	if len(matches) == 0 {
		return 0
	}

	bestCorr := matches[0].Correlation

	// Confidence factors:
	// 1. Absolute correlation strength
	// 2. Gap to next best match (peak sharpness)

	// Base confidence from correlation
	confidence := bestCorr

	// Boost if clear gap to second best
	if len(matches) > 1 {
		gap := bestCorr - matches[1].Correlation
		sharpness := gap / bestCorr
		confidence = confidence * (1 + sharpness)
	} else {
		// Only one match - boost confidence
		confidence *= 1.1
	}

	// Clamp to [0, 1]
	if confidence > 1 {
		confidence = 1
	}
	if confidence < 0 {
		confidence = 0
	}

	return confidence
}

// CrossCorrelation computes the cross-correlation between two signals
// Returns the correlation values and the lag offsets
func CrossCorrelation(x, y []float64) ([]float64, []int) {
	n := len(x)
	m := len(y)

	if n == 0 || m == 0 {
		return nil, nil
	}

	// Use the shorter signal as the sliding window
	if n > m {
		x, y = y, x
		n, m = m, n
	}

	// Normalize both signals
	xNorm := make([]float64, n)
	copy(xNorm, x)
	normalizeSlice(xNorm)

	yNorm := make([]float64, m)
	copy(yNorm, y)
	normalizeSlice(yNorm)

	// Compute correlation at each lag
	numLags := m - n + 1
	correlations := make([]float64, numLags)
	lags := make([]int, numLags)

	for lag := 0; lag < numLags; lag++ {
		correlations[lag] = pearsonCorrelation(xNorm, yNorm[lag:lag+n])
		lags[lag] = lag
	}

	return correlations, lags
}

// FindBestLag finds the lag with highest correlation
func FindBestLag(correlations []float64, lags []int) (int, float64) {
	if len(correlations) == 0 {
		return 0, 0
	}

	bestIdx := 0
	bestCorr := correlations[0]

	for i, corr := range correlations {
		if corr > bestCorr {
			bestCorr = corr
			bestIdx = i
		}
	}

	return lags[bestIdx], bestCorr
}
