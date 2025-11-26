package enf

import (
	"errors"
	"math"

	"github.com/auditify/auditify/internal/audio"
	"github.com/auditify/auditify/pkg/models"
)

// ExtractorConfig holds configuration for ENF extraction
type ExtractorConfig struct {
	NominalFrequency float64 // 50 Hz for Europe, 60 Hz for Americas
	FilterBandwidth  float64 // Bandwidth around nominal (typically 1-2 Hz)
	DownsampleRate   int     // Target sample rate after filtering (200-1000 Hz)
	WindowSize       int     // STFT window size
	HopSize          int     // STFT hop size (overlap)
}

// DefaultExtractorConfig returns a default configuration for 50 Hz grids
func DefaultExtractorConfig() ExtractorConfig {
	return ExtractorConfig{
		NominalFrequency: 50.0,
		FilterBandwidth:  2.0,  // ±1 Hz
		DownsampleRate:   500,  // 500 Hz is sufficient for 50 Hz analysis
		WindowSize:       4096, // ~8 seconds at 500 Hz
		HopSize:          2048, // 50% overlap
	}
}

// ExtractorConfig60Hz returns configuration for 60 Hz grids (Americas)
func ExtractorConfig60Hz() ExtractorConfig {
	return ExtractorConfig{
		NominalFrequency: 60.0,
		FilterBandwidth:  2.0,
		DownsampleRate:   500,
		WindowSize:       4096,
		HopSize:          2048,
	}
}

// Extractor extracts ENF signals from audio data
type Extractor struct {
	config ExtractorConfig
}

// NewExtractor creates a new ENF extractor with the given configuration
func NewExtractor(config ExtractorConfig) *Extractor {
	return &Extractor{config: config}
}

// NominalFrequency returns the configured nominal grid frequency
func (e *Extractor) NominalFrequency() float64 {
	return e.config.NominalFrequency
}

// ExtractFromAudio extracts the ENF trace from audio data
func (e *Extractor) ExtractFromAudio(audioData *audio.AudioData) (*models.ENFTrace, error) {
	if audioData == nil || len(audioData.Samples) == 0 {
		return nil, errors.New("no audio data provided")
	}

	// Step 1: Apply bandpass filter around nominal frequency
	filter, err := NewButterworthBandpass(
		e.config.NominalFrequency,
		e.config.FilterBandwidth,
		float64(audioData.SampleRate),
		4, // 4th order filter
	)
	if err != nil {
		return nil, err
	}

	filtered := filter.Apply(audioData.Samples)

	// Step 2: Downsample to reduce data and speed up STFT
	downsampled := &audio.AudioData{
		Samples:    filtered,
		SampleRate: audioData.SampleRate,
		Channels:   1,
		Duration:   audioData.Duration,
	}

	if audioData.SampleRate > e.config.DownsampleRate {
		downsampled = audio.Resample(downsampled, e.config.DownsampleRate)
	}

	// Step 3: Compute STFT
	stftConfig := STFTConfig{
		WindowSize: e.config.WindowSize,
		HopSize:    e.config.HopSize,
		SampleRate: float64(downsampled.SampleRate),
	}

	stftResult, err := STFT(downsampled.Samples, stftConfig)
	if err != nil {
		return nil, err
	}

	// Step 4: Extract peak frequencies in the ENF band
	minFreq := e.config.NominalFrequency - e.config.FilterBandwidth/2
	maxFreq := e.config.NominalFrequency + e.config.FilterBandwidth/2

	frequencies := stftResult.ExtractPeakFrequencies(minFreq, maxFreq)

	// Step 5: Apply median filter to remove outliers
	frequencies = MedianFilter(frequencies, 5)

	// Convert timestamps to seconds from audio start
	timestamps := make([]float64, len(stftResult.TimeStamps))
	copy(timestamps, stftResult.TimeStamps)

	return &models.ENFTrace{
		Frequencies: frequencies,
		Timestamps:  timestamps,
		SampleRate:  1.0 / stftResult.TimeResolution(), // ENF samples per second
		Duration:    audioData.Duration,
	}, nil
}

// ExtractFromFile extracts ENF from an audio file
func (e *Extractor) ExtractFromFile(path string) (*models.ENFTrace, error) {
	audioData, err := audio.DecodeFile(path)
	if err != nil {
		return nil, err
	}

	return e.ExtractFromAudio(audioData)
}

// Quality represents the quality assessment of an ENF extraction
type Quality struct {
	SNR            float64 // Signal-to-noise ratio estimate
	Stability      float64 // Frequency stability (lower variance = higher stability)
	Coverage       float64 // Percentage of valid frequency readings
	OverallScore   float64 // Combined quality score (0-1)
}

// AssessQuality evaluates the quality of an extracted ENF trace
func AssessQuality(trace *models.ENFTrace, nominalFreq float64) Quality {
	if len(trace.Frequencies) == 0 {
		return Quality{}
	}

	// Count valid readings (within reasonable range of nominal)
	validCount := 0
	var validFreqs []float64
	for _, f := range trace.Frequencies {
		if f >= nominalFreq-1 && f <= nominalFreq+1 {
			validCount++
			validFreqs = append(validFreqs, f)
		}
	}

	coverage := float64(validCount) / float64(len(trace.Frequencies))

	if len(validFreqs) < 2 {
		return Quality{Coverage: coverage, OverallScore: coverage * 0.1}
	}

	// Calculate mean and variance
	var sum, sumSq float64
	for _, f := range validFreqs {
		sum += f
		sumSq += f * f
	}
	mean := sum / float64(len(validFreqs))
	variance := sumSq/float64(len(validFreqs)) - mean*mean

	// Stability: inverse of standard deviation, normalized
	// Good stability: std < 0.01 Hz, Poor stability: std > 0.1 Hz
	std := math.Sqrt(variance)
	stability := 1.0 - math.Min(std/0.1, 1.0)

	// SNR estimate: based on how close to nominal and variance
	// This is a rough estimate since we don't have the original signal
	deviation := math.Abs(mean - nominalFreq)
	snr := 20 * math.Log10(1.0/(deviation+0.001)) // dB-like metric

	// Normalize SNR to 0-1 range
	snrNorm := math.Max(0, math.Min(1, (snr+20)/60))

	// Overall score
	overallScore := (coverage*0.3 + stability*0.4 + snrNorm*0.3)

	return Quality{
		SNR:          snr,
		Stability:    stability,
		Coverage:     coverage,
		OverallScore: overallScore,
	}
}

// CompareTraces computes similarity between two ENF traces
// Returns correlation coefficient in range [-1, 1]
func CompareTraces(trace1, trace2 *models.ENFTrace) float64 {
	if len(trace1.Frequencies) == 0 || len(trace2.Frequencies) == 0 {
		return 0
	}

	// Use the shorter trace
	n := len(trace1.Frequencies)
	if len(trace2.Frequencies) < n {
		n = len(trace2.Frequencies)
	}

	// Compute Pearson correlation
	var sum1, sum2, sum1Sq, sum2Sq, sumProd float64
	for i := 0; i < n; i++ {
		sum1 += trace1.Frequencies[i]
		sum2 += trace2.Frequencies[i]
		sum1Sq += trace1.Frequencies[i] * trace1.Frequencies[i]
		sum2Sq += trace2.Frequencies[i] * trace2.Frequencies[i]
		sumProd += trace1.Frequencies[i] * trace2.Frequencies[i]
	}

	nf := float64(n)
	num := sumProd - (sum1*sum2)/nf
	den := math.Sqrt((sum1Sq - sum1*sum1/nf) * (sum2Sq - sum2*sum2/nf))

	if den == 0 {
		return 0
	}

	return num / den
}

// NormalizeTrace normalizes an ENF trace to zero mean and unit variance
func NormalizeTrace(trace *models.ENFTrace) *models.ENFTrace {
	if len(trace.Frequencies) == 0 {
		return trace
	}

	// Compute mean
	var sum float64
	for _, f := range trace.Frequencies {
		sum += f
	}
	mean := sum / float64(len(trace.Frequencies))

	// Compute std dev
	var sumSq float64
	for _, f := range trace.Frequencies {
		diff := f - mean
		sumSq += diff * diff
	}
	std := math.Sqrt(sumSq / float64(len(trace.Frequencies)))

	if std == 0 {
		std = 1 // Avoid division by zero
	}

	// Normalize
	normalized := make([]float64, len(trace.Frequencies))
	for i, f := range trace.Frequencies {
		normalized[i] = (f - mean) / std
	}

	return &models.ENFTrace{
		Frequencies: normalized,
		Timestamps:  trace.Timestamps,
		SampleRate:  trace.SampleRate,
		Duration:    trace.Duration,
	}
}
