package enf

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultSTFTConfig(t *testing.T) {
	config := DefaultSTFTConfig(1000.0)

	assert.Equal(t, 8192, config.WindowSize)
	assert.Equal(t, 4096, config.HopSize)
	assert.Equal(t, 1000.0, config.SampleRate)
}

func TestDefaultSTFTConfig_LowSampleRate(t *testing.T) {
	config := DefaultSTFTConfig(500.0)

	assert.Equal(t, 4096, config.WindowSize)
	assert.Equal(t, 2048, config.HopSize)
}

func TestSTFT_Basic(t *testing.T) {
	const sampleRate = 1000.0
	const signalFreq = 50.0
	const duration = 10.0 // 10 seconds

	// Generate a 50 Hz sine wave
	numSamples := int(sampleRate * duration)
	samples := make([]float64, numSamples)
	for i := range samples {
		t := float64(i) / sampleRate
		samples[i] = math.Sin(2 * math.Pi * signalFreq * t)
	}

	config := STFTConfig{
		WindowSize: 1024,
		HopSize:    512,
		SampleRate: sampleRate,
	}

	result, err := STFT(samples, config)
	require.NoError(t, err)

	// Check dimensions
	expectedFrames := (numSamples - config.WindowSize) / config.HopSize + 1
	assert.Len(t, result.Magnitude, expectedFrames)
	assert.Len(t, result.TimeStamps, expectedFrames)
	assert.Len(t, result.FreqBins, config.WindowSize/2+1)

	// Check that frequency bins are correct
	assert.Equal(t, 0.0, result.FreqBins[0])
	assert.InDelta(t, sampleRate/2, result.FreqBins[len(result.FreqBins)-1], 1.0)

	// Check time stamps
	assert.Greater(t, result.TimeStamps[1]-result.TimeStamps[0], 0.0)
}

func TestSTFT_DetectsSineWave(t *testing.T) {
	const sampleRate = 1000.0
	const signalFreq = 50.0
	const duration = 5.0

	// Generate a 50 Hz sine wave
	numSamples := int(sampleRate * duration)
	samples := make([]float64, numSamples)
	for i := range samples {
		t := float64(i) / sampleRate
		samples[i] = math.Sin(2 * math.Pi * signalFreq * t)
	}

	config := STFTConfig{
		WindowSize: 2048,
		HopSize:    1024,
		SampleRate: sampleRate,
	}

	result, err := STFT(samples, config)
	require.NoError(t, err)

	// Extract peak frequencies around 50 Hz
	peaks := result.ExtractPeakFrequencies(40.0, 60.0)

	// All peaks should be close to 50 Hz
	for _, peak := range peaks {
		assert.InDelta(t, signalFreq, peak, 2.0,
			"Peak frequency should be close to signal frequency")
	}
}

func TestSTFT_FrequencyResolution(t *testing.T) {
	config := STFTConfig{
		WindowSize: 8192,
		HopSize:    4096,
		SampleRate: 1000.0,
	}

	samples := make([]float64, 16384) // Enough for 2 frames
	result, err := STFT(samples, config)
	require.NoError(t, err)

	// Frequency resolution = SampleRate / WindowSize = 1000/8192 ≈ 0.122 Hz
	expectedResolution := 1000.0 / 8192.0
	assert.InDelta(t, expectedResolution, result.FrequencyResolution(), 0.001)
}

func TestSTFT_TimeResolution(t *testing.T) {
	config := STFTConfig{
		WindowSize: 2048,
		HopSize:    1024,
		SampleRate: 1000.0,
	}

	samples := make([]float64, 8192)
	result, err := STFT(samples, config)
	require.NoError(t, err)

	// Time resolution = HopSize / SampleRate = 1024/1000 = 1.024 seconds
	expectedResolution := 1024.0 / 1000.0
	assert.InDelta(t, expectedResolution, result.TimeResolution(), 0.001)
}

func TestSTFT_TooShort(t *testing.T) {
	config := STFTConfig{
		WindowSize: 1024,
		HopSize:    512,
		SampleRate: 1000.0,
	}

	// Signal too short (less than window size)
	samples := make([]float64, 512)
	_, err := STFT(samples, config)
	assert.Error(t, err)
}

func TestSTFT_InvalidConfig(t *testing.T) {
	samples := make([]float64, 4096)

	// Zero window size
	_, err := STFT(samples, STFTConfig{WindowSize: 0, HopSize: 512, SampleRate: 1000})
	assert.Error(t, err)

	// Zero hop size
	_, err = STFT(samples, STFTConfig{WindowSize: 1024, HopSize: 0, SampleRate: 1000})
	assert.Error(t, err)
}

func TestSTFTResult_GetFrequencyRange(t *testing.T) {
	const sampleRate = 1000.0

	// Generate signal with 50 Hz component
	numSamples := 8192
	samples := make([]float64, numSamples)
	for i := range samples {
		t := float64(i) / sampleRate
		samples[i] = math.Sin(2 * math.Pi * 50 * t)
	}

	config := STFTConfig{
		WindowSize: 1024,
		HopSize:    512,
		SampleRate: sampleRate,
	}

	result, err := STFT(samples, config)
	require.NoError(t, err)

	// Extract 45-55 Hz range
	magnitudes, freqBins := result.GetFrequencyRange(45.0, 55.0)

	assert.NotNil(t, magnitudes)
	assert.NotNil(t, freqBins)

	// Check all frequency bins are in range
	for _, f := range freqBins {
		assert.GreaterOrEqual(t, f, 45.0)
		assert.LessOrEqual(t, f, 55.0)
	}

	// Check we have data for all frames
	assert.Len(t, magnitudes, len(result.Magnitude))
}

func TestSTFTResult_GetFrequencyRange_OutOfBounds(t *testing.T) {
	samples := make([]float64, 4096)
	config := STFTConfig{
		WindowSize: 1024,
		HopSize:    512,
		SampleRate: 1000.0,
	}

	result, err := STFT(samples, config)
	require.NoError(t, err)

	// Request frequencies beyond Nyquist
	magnitudes, _ := result.GetFrequencyRange(600.0, 700.0) // Nyquist = 500 Hz
	assert.Nil(t, magnitudes)
}

func TestHammingWindow(t *testing.T) {
	window := hammingWindow(1024)

	assert.Len(t, window, 1024)

	// Hamming window should be symmetric
	for i := 0; i < 512; i++ {
		assert.InDelta(t, window[i], window[1023-i], 0.0001)
	}

	// First and last values should be close to 0.08 (not zero like Hanning)
	assert.InDelta(t, 0.08, window[0], 0.01)
	assert.InDelta(t, 0.08, window[1023], 0.01)

	// Center value should be 1.0
	assert.InDelta(t, 1.0, window[511], 0.01)
}

func TestHanningWindow(t *testing.T) {
	window := hanningWindow(1024)

	assert.Len(t, window, 1024)

	// Hanning window should be symmetric
	for i := 0; i < 512; i++ {
		assert.InDelta(t, window[i], window[1023-i], 0.0001)
	}

	// First and last values should be close to 0
	assert.InDelta(t, 0.0, window[0], 0.01)
	assert.InDelta(t, 0.0, window[1023], 0.01)

	// Center value should be 1.0
	assert.InDelta(t, 1.0, window[511], 0.01)
}

func TestSTFT_MultipleFrequencies(t *testing.T) {
	const sampleRate = 1000.0
	const duration = 5.0

	// Generate signal with 50 Hz and 100 Hz components
	numSamples := int(sampleRate * duration)
	samples := make([]float64, numSamples)
	for i := range samples {
		t := float64(i) / sampleRate
		samples[i] = math.Sin(2*math.Pi*50*t) + 0.5*math.Sin(2*math.Pi*100*t)
	}

	config := STFTConfig{
		WindowSize: 2048,
		HopSize:    1024,
		SampleRate: sampleRate,
	}

	result, err := STFT(samples, config)
	require.NoError(t, err)

	// Check for peak at 50 Hz
	peaks50 := result.ExtractPeakFrequencies(45.0, 55.0)
	for _, peak := range peaks50 {
		assert.InDelta(t, 50.0, peak, 2.0)
	}

	// Check for peak at 100 Hz
	peaks100 := result.ExtractPeakFrequencies(95.0, 105.0)
	for _, peak := range peaks100 {
		assert.InDelta(t, 100.0, peak, 2.0)
	}
}

// Benchmark STFT
func BenchmarkSTFT(b *testing.B) {
	const sampleRate = 1000.0
	const duration = 60.0 // 1 minute

	numSamples := int(sampleRate * duration)
	samples := make([]float64, numSamples)
	for i := range samples {
		t := float64(i) / sampleRate
		samples[i] = math.Sin(2 * math.Pi * 50 * t)
	}

	config := STFTConfig{
		WindowSize: 8192,
		HopSize:    4096,
		SampleRate: sampleRate,
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		STFT(samples, config)
	}
}
