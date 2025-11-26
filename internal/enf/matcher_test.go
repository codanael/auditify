package enf

import (
	"math"
	"testing"

	"github.com/auditify/auditify/pkg/models"
	"github.com/stretchr/testify/assert"
)

func TestDefaultMatchConfig(t *testing.T) {
	config := DefaultMatchConfig()

	assert.Equal(t, "CE", config.Region)
	assert.Greater(t, config.SearchWindow.Hours(), 0.0)
	assert.Greater(t, config.MinCorrelation, 0.0)
	assert.Greater(t, config.MaxAlternatives, 0)
}

func TestPearsonCorrelation_Identical(t *testing.T) {
	x := []float64{1, 2, 3, 4, 5}
	corr := pearsonCorrelation(x, x)
	assert.InDelta(t, 1.0, corr, 0.001)
}

func TestPearsonCorrelation_Opposite(t *testing.T) {
	x := []float64{1, 2, 3, 4, 5}
	y := []float64{5, 4, 3, 2, 1}
	corr := pearsonCorrelation(x, y)
	assert.InDelta(t, -1.0, corr, 0.001)
}

func TestPearsonCorrelation_Uncorrelated(t *testing.T) {
	// Orthogonal signals
	x := []float64{1, 0, -1, 0}
	y := []float64{0, 1, 0, -1}
	corr := pearsonCorrelation(x, y)
	assert.InDelta(t, 0.0, corr, 0.001)
}

func TestPearsonCorrelation_DifferentLengths(t *testing.T) {
	x := []float64{1, 2, 3}
	y := []float64{1, 2, 3, 4, 5}
	corr := pearsonCorrelation(x, y)
	assert.Equal(t, 0.0, corr) // Should return 0 for different lengths
}

func TestPearsonCorrelation_Empty(t *testing.T) {
	corr := pearsonCorrelation([]float64{}, []float64{})
	assert.Equal(t, 0.0, corr)
}

func TestNormalizeSlice(t *testing.T) {
	s := []float64{1, 2, 3, 4, 5}
	normalizeSlice(s)

	// Check mean is ~0
	var sum float64
	for _, v := range s {
		sum += v
	}
	mean := sum / float64(len(s))
	assert.InDelta(t, 0.0, mean, 0.001)

	// Check std is ~1
	var sumSq float64
	for _, v := range s {
		sumSq += v * v
	}
	std := math.Sqrt(sumSq / float64(len(s)))
	assert.InDelta(t, 1.0, std, 0.001)
}

func TestNormalizeSlice_Constant(t *testing.T) {
	s := []float64{5, 5, 5, 5, 5}
	normalizeSlice(s) // Should not panic on zero std
}

func TestNormalizeSlice_Empty(t *testing.T) {
	s := []float64{}
	normalizeSlice(s) // Should not panic
}

func TestCalculateConfidence_SingleMatch(t *testing.T) {
	matches := []Match{
		{Correlation: 0.9},
	}
	conf := calculateConfidence(matches)
	assert.Greater(t, conf, 0.9) // Should get boosted
	assert.LessOrEqual(t, conf, 1.0)
}

func TestCalculateConfidence_MultipleMatches(t *testing.T) {
	// Clear winner
	matches := []Match{
		{Correlation: 0.95},
		{Correlation: 0.6},
		{Correlation: 0.5},
	}
	conf := calculateConfidence(matches)
	assert.Greater(t, conf, 0.9)
}

func TestCalculateConfidence_CloseMatches(t *testing.T) {
	// Close matches - less confident
	matches := []Match{
		{Correlation: 0.8},
		{Correlation: 0.79},
		{Correlation: 0.78},
	}
	conf := calculateConfidence(matches)
	assert.Less(t, conf, 0.9) // Should be lower due to ambiguity
}

func TestCalculateConfidence_Empty(t *testing.T) {
	conf := calculateConfidence([]Match{})
	assert.Equal(t, 0.0, conf)
}

func TestCrossCorrelation_SameSignal(t *testing.T) {
	x := []float64{1, 2, 3, 4, 5}
	corrs, lags := CrossCorrelation(x, x)

	assert.Len(t, corrs, 1)
	assert.Len(t, lags, 1)
	assert.InDelta(t, 1.0, corrs[0], 0.001)
	assert.Equal(t, 0, lags[0])
}

func TestCrossCorrelation_SlidingWindow(t *testing.T) {
	// Short signal inside longer signal
	short := []float64{1, 2, 3}
	long := []float64{0, 0, 1, 2, 3, 0, 0}

	corrs, lags := CrossCorrelation(short, long)

	// Should find best correlation at lag 2
	bestLag, bestCorr := FindBestLag(corrs, lags)
	assert.Equal(t, 2, bestLag)
	assert.InDelta(t, 1.0, bestCorr, 0.001)
}

func TestCrossCorrelation_NoMatch(t *testing.T) {
	x := []float64{1, 1, 1}
	y := []float64{-1, -1, -1, -1, -1}

	corrs, lags := CrossCorrelation(x, y)

	// All correlations should be undefined (constant signal)
	// After normalization, constant signals become zero
	assert.NotEmpty(t, corrs)
	assert.Len(t, lags, len(corrs))
}

func TestCrossCorrelation_Empty(t *testing.T) {
	corrs, lags := CrossCorrelation([]float64{}, []float64{1, 2, 3})
	assert.Nil(t, corrs)
	assert.Nil(t, lags)
}

func TestFindBestLag_Empty(t *testing.T) {
	lag, corr := FindBestLag([]float64{}, []int{})
	assert.Equal(t, 0, lag)
	assert.Equal(t, 0.0, corr)
}

func TestFindBestLag_Multiple(t *testing.T) {
	correlations := []float64{0.5, 0.8, 0.6, 0.9, 0.7}
	lags := []int{0, 1, 2, 3, 4}

	bestLag, bestCorr := FindBestLag(correlations, lags)
	assert.Equal(t, 3, bestLag)
	assert.Equal(t, 0.9, bestCorr)
}

// Test with realistic ENF-like data
func TestCrossCorrelation_RealisticENF(t *testing.T) {
	// Generate a realistic ENF-like signal
	extractedLen := 100
	referenceLen := 500
	matchOffset := 200

	// Generate reference with slow variations
	reference := make([]float64, referenceLen)
	for i := range reference {
		t := float64(i) / float64(referenceLen)
		reference[i] = 50.0 + 0.05*math.Sin(2*math.Pi*t) + 0.02*math.Sin(10*2*math.Pi*t)
	}

	// Extract portion of reference (with small noise)
	extracted := make([]float64, extractedLen)
	for i := range extracted {
		extracted[i] = reference[matchOffset+i] + 0.001*float64(i%3-1)
	}

	// Create trace from extracted
	trace := &models.ENFTrace{Frequencies: extracted}

	// Find match
	corrs, lags := CrossCorrelation(trace.Frequencies, reference)
	bestLag, bestCorr := FindBestLag(corrs, lags)

	assert.InDelta(t, matchOffset, bestLag, 5, "Should find correct offset")
	assert.Greater(t, bestCorr, 0.9, "Should have high correlation")
}

// Benchmark correlation
func BenchmarkPearsonCorrelation(b *testing.B) {
	x := make([]float64, 1000)
	y := make([]float64, 1000)
	for i := range x {
		x[i] = math.Sin(float64(i) * 0.1)
		y[i] = math.Sin(float64(i)*0.1 + 0.1)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pearsonCorrelation(x, y)
	}
}

func BenchmarkCrossCorrelation(b *testing.B) {
	short := make([]float64, 100)
	long := make([]float64, 10000)
	for i := range short {
		short[i] = math.Sin(float64(i) * 0.1)
	}
	for i := range long {
		long[i] = math.Sin(float64(i) * 0.1)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		CrossCorrelation(short, long)
	}
}
