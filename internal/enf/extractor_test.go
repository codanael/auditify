package enf

import (
	"math"
	"testing"

	"github.com/auditify/auditify/internal/audio"
	"github.com/auditify/auditify/pkg/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultExtractorConfig(t *testing.T) {
	config := DefaultExtractorConfig()

	assert.Equal(t, 50.0, config.NominalFrequency)
	assert.Equal(t, 2.0, config.FilterBandwidth)
	assert.Equal(t, 500, config.DownsampleRate)
}

func TestExtractorConfig60Hz(t *testing.T) {
	config := ExtractorConfig60Hz()

	assert.Equal(t, 60.0, config.NominalFrequency)
}

func TestExtractor_ExtractFromAudio(t *testing.T) {
	// Generate test audio with a 50 Hz signal (simulating ENF)
	const sampleRate = 8000
	const duration = 30.0 // 30 seconds
	const enfFreq = 50.02 // Slightly above nominal to simulate real ENF

	numSamples := int(sampleRate * duration)
	samples := make([]float64, numSamples)
	for i := range samples {
		tSec := float64(i) / float64(sampleRate)
		// Add ENF signal + some noise
		samples[i] = math.Sin(2*math.Pi*enfFreq*tSec) + 0.1*math.Sin(2*math.Pi*100*tSec)
	}

	audioData := &audio.AudioData{
		Samples:    samples,
		SampleRate: sampleRate,
		Channels:   1,
		Duration:   duration,
	}

	extractor := NewExtractor(DefaultExtractorConfig())
	trace, err := extractor.ExtractFromAudio(audioData)
	require.NoError(t, err)
	require.NotNil(t, trace)

	// Check trace properties
	assert.Greater(t, len(trace.Frequencies), 0)
	assert.Equal(t, len(trace.Frequencies), len(trace.Timestamps))
	assert.InDelta(t, duration, trace.Duration, 0.1)

	// Check that extracted frequencies are close to the ENF
	for _, f := range trace.Frequencies {
		// Should be within the filter bandwidth of nominal
		assert.InDelta(t, 50.0, f, 1.0, "Extracted frequency should be near 50 Hz")
	}
}

func TestExtractor_ExtractFromAudio_NoData(t *testing.T) {
	extractor := NewExtractor(DefaultExtractorConfig())

	_, err := extractor.ExtractFromAudio(nil)
	assert.Error(t, err)

	_, err = extractor.ExtractFromAudio(&audio.AudioData{})
	assert.Error(t, err)
}

func TestExtractor_ShortAudio(t *testing.T) {
	// Audio too short for STFT
	audioData := &audio.AudioData{
		Samples:    make([]float64, 100), // Very short
		SampleRate: 1000,
		Channels:   1,
		Duration:   0.1,
	}

	extractor := NewExtractor(DefaultExtractorConfig())
	_, err := extractor.ExtractFromAudio(audioData)
	assert.Error(t, err, "Should fail for audio shorter than window size")
}

func TestAssessQuality_GoodSignal(t *testing.T) {
	// Create a trace with stable frequencies near nominal
	trace := &models.ENFTrace{
		Frequencies: make([]float64, 100),
		Duration:    100,
	}
	for i := range trace.Frequencies {
		// Small variation around 50 Hz
		trace.Frequencies[i] = 50.0 + 0.01*math.Sin(float64(i)*0.1)
	}

	quality := AssessQuality(trace, 50.0)

	assert.InDelta(t, 1.0, quality.Coverage, 0.01, "All readings should be valid")
	assert.Greater(t, quality.Stability, 0.8, "Should have high stability")
	assert.Greater(t, quality.OverallScore, 0.7, "Should have good overall score")
}

func TestAssessQuality_NoisySignal(t *testing.T) {
	trace := &models.ENFTrace{
		Frequencies: make([]float64, 100),
		Duration:    100,
	}
	for i := range trace.Frequencies {
		// Large variation
		trace.Frequencies[i] = 50.0 + 0.5*math.Sin(float64(i)*0.5)
	}

	quality := AssessQuality(trace, 50.0)

	assert.Equal(t, 1.0, quality.Coverage, "All readings should still be valid")
	assert.Less(t, quality.Stability, 0.5, "Should have low stability due to high variance")
}

func TestAssessQuality_MissingData(t *testing.T) {
	trace := &models.ENFTrace{
		Frequencies: []float64{50.0, 45.0, 55.0, 50.0, 0.0, 100.0, 50.0},
		Duration:    7,
	}

	quality := AssessQuality(trace, 50.0)

	// Only 3 out of 7 readings are valid (within ±1 Hz of 50)
	assert.Less(t, quality.Coverage, 0.5)
}

func TestAssessQuality_EmptyTrace(t *testing.T) {
	trace := &models.ENFTrace{}
	quality := AssessQuality(trace, 50.0)

	assert.Equal(t, 0.0, quality.SNR)
	assert.Equal(t, 0.0, quality.OverallScore)
}

func TestCompareTraces_Identical(t *testing.T) {
	trace := &models.ENFTrace{
		Frequencies: []float64{50.0, 50.01, 49.99, 50.02, 49.98},
	}

	correlation := CompareTraces(trace, trace)

	assert.InDelta(t, 1.0, correlation, 0.001, "Identical traces should have correlation 1.0")
}

func TestCompareTraces_Opposite(t *testing.T) {
	trace1 := &models.ENFTrace{
		Frequencies: []float64{1, 2, 3, 4, 5},
	}
	trace2 := &models.ENFTrace{
		Frequencies: []float64{5, 4, 3, 2, 1},
	}

	correlation := CompareTraces(trace1, trace2)

	assert.InDelta(t, -1.0, correlation, 0.001, "Opposite traces should have correlation -1.0")
}

func TestCompareTraces_Uncorrelated(t *testing.T) {
	trace1 := &models.ENFTrace{
		Frequencies: []float64{1, 0, 1, 0, 1},
	}
	trace2 := &models.ENFTrace{
		Frequencies: []float64{0, 1, 0, 1, 0},
	}

	correlation := CompareTraces(trace1, trace2)

	assert.InDelta(t, -1.0, correlation, 0.1, "Out-of-phase signals should be negatively correlated")
}

func TestCompareTraces_DifferentLengths(t *testing.T) {
	trace1 := &models.ENFTrace{
		Frequencies: []float64{1, 2, 3, 4, 5, 6, 7, 8},
	}
	trace2 := &models.ENFTrace{
		Frequencies: []float64{1, 2, 3, 4, 5},
	}

	// Should use shorter length
	correlation := CompareTraces(trace1, trace2)
	assert.InDelta(t, 1.0, correlation, 0.001)
}

func TestCompareTraces_Empty(t *testing.T) {
	empty := &models.ENFTrace{}
	nonEmpty := &models.ENFTrace{Frequencies: []float64{1, 2, 3}}

	assert.Equal(t, 0.0, CompareTraces(empty, nonEmpty))
	assert.Equal(t, 0.0, CompareTraces(nonEmpty, empty))
	assert.Equal(t, 0.0, CompareTraces(empty, empty))
}

func TestNormalizeTrace(t *testing.T) {
	trace := &models.ENFTrace{
		Frequencies: []float64{50.0, 50.1, 49.9, 50.2, 49.8},
		Timestamps:  []float64{0, 1, 2, 3, 4},
		SampleRate:  1.0,
		Duration:    5.0,
	}

	normalized := NormalizeTrace(trace)

	// Check that mean is ~0 and std is ~1
	var sum, sumSq float64
	for _, f := range normalized.Frequencies {
		sum += f
		sumSq += f * f
	}
	mean := sum / float64(len(normalized.Frequencies))
	variance := sumSq/float64(len(normalized.Frequencies)) - mean*mean
	std := math.Sqrt(variance)

	assert.InDelta(t, 0.0, mean, 0.01, "Normalized mean should be 0")
	assert.InDelta(t, 1.0, std, 0.01, "Normalized std should be 1")

	// Original trace should be unchanged
	assert.Equal(t, 50.0, trace.Frequencies[0])
}

func TestNormalizeTrace_Empty(t *testing.T) {
	trace := &models.ENFTrace{}
	normalized := NormalizeTrace(trace)
	assert.Equal(t, trace, normalized)
}

func TestNormalizeTrace_Constant(t *testing.T) {
	// All same values (std = 0)
	trace := &models.ENFTrace{
		Frequencies: []float64{50, 50, 50, 50, 50},
	}

	normalized := NormalizeTrace(trace)

	// Should handle zero std gracefully
	assert.Len(t, normalized.Frequencies, 5)
}

// Benchmark extraction
func BenchmarkExtractor(b *testing.B) {
	// Generate 60 seconds of audio
	const sampleRate = 8000
	const duration = 60.0

	numSamples := int(sampleRate * duration)
	samples := make([]float64, numSamples)
	for i := range samples {
		t := float64(i) / float64(sampleRate)
		samples[i] = math.Sin(2*math.Pi*50.02*t) + 0.1*math.Sin(2*math.Pi*100*t)
	}

	audioData := &audio.AudioData{
		Samples:    samples,
		SampleRate: sampleRate,
		Channels:   1,
		Duration:   duration,
	}

	extractor := NewExtractor(DefaultExtractorConfig())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		extractor.ExtractFromAudio(audioData)
	}
}

func BenchmarkCompareTraces(b *testing.B) {
	trace1 := &models.ENFTrace{
		Frequencies: make([]float64, 1000),
	}
	trace2 := &models.ENFTrace{
		Frequencies: make([]float64, 1000),
	}
	for i := range trace1.Frequencies {
		trace1.Frequencies[i] = 50.0 + 0.01*math.Sin(float64(i)*0.1)
		trace2.Frequencies[i] = 50.0 + 0.01*math.Sin(float64(i)*0.1+0.5)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		CompareTraces(trace1, trace2)
	}
}
