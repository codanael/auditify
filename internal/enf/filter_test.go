package enf

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewButterworthBandpass(t *testing.T) {
	tests := []struct {
		name       string
		centerFreq float64
		bandwidth  float64
		sampleRate float64
		order      int
		wantErr    bool
	}{
		{"valid 50Hz filter", 50, 2, 1000, 2, false},
		{"valid 60Hz filter", 60, 2, 1000, 2, false},
		{"order too low", 50, 2, 1000, 0, true},
		{"order too high", 50, 2, 1000, 11, true},
		{"negative frequency", -50, 2, 1000, 2, true},
		{"above Nyquist", 450, 200, 1000, 2, true},
		{"zero bandwidth", 50, 0, 1000, 2, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter, err := NewButterworthBandpass(tt.centerFreq, tt.bandwidth, tt.sampleRate, tt.order)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, filter)
			assert.NotEmpty(t, filter.b)
			assert.NotEmpty(t, filter.a)
		})
	}
}

func TestButterworthBandpass_PassesCenterFrequency(t *testing.T) {
	const sampleRate = 1000.0
	const centerFreq = 50.0
	const bandwidth = 2.0

	filter, err := NewButterworthBandpass(centerFreq, bandwidth, sampleRate, 2)
	require.NoError(t, err)

	// Generate a 50 Hz sine wave (should pass through)
	duration := 2.0
	numSamples := int(sampleRate * duration)
	input := make([]float64, numSamples)
	for i := range input {
		t := float64(i) / sampleRate
		input[i] = math.Sin(2 * math.Pi * centerFreq * t)
	}

	output := filter.Apply(input)

	// Output should have similar amplitude (some attenuation is OK)
	inputPower := signalPower(input)
	outputPower := signalPower(output)

	// Should retain at least 50% of power at center frequency
	assert.Greater(t, outputPower/inputPower, 0.5,
		"Center frequency should pass through filter")
}

func TestButterworthBandpass_AttenuatesOutOfBand(t *testing.T) {
	const sampleRate = 1000.0
	const centerFreq = 50.0
	const bandwidth = 2.0

	filter, err := NewButterworthBandpass(centerFreq, bandwidth, sampleRate, 4)
	require.NoError(t, err)

	// Generate a 200 Hz sine wave (should be attenuated)
	duration := 2.0
	numSamples := int(sampleRate * duration)
	input := make([]float64, numSamples)
	for i := range input {
		t := float64(i) / sampleRate
		input[i] = math.Sin(2 * math.Pi * 200 * t)
	}

	output := filter.Apply(input)

	inputPower := signalPower(input)
	outputPower := signalPower(output)

	// Should attenuate significantly (less than 10% power)
	assert.Less(t, outputPower/inputPower, 0.1,
		"Out-of-band frequency should be attenuated")
}

func TestButterworthBandpass_MixedSignal(t *testing.T) {
	const sampleRate = 1000.0
	const centerFreq = 50.0
	const bandwidth = 2.0

	filter, err := NewButterworthBandpass(centerFreq, bandwidth, sampleRate, 4)
	require.NoError(t, err)

	// Generate mixed signal: 50 Hz (pass) + 200 Hz (reject)
	duration := 2.0
	numSamples := int(sampleRate * duration)
	input := make([]float64, numSamples)
	for i := range input {
		t := float64(i) / sampleRate
		input[i] = math.Sin(2*math.Pi*50*t) + math.Sin(2*math.Pi*200*t)
	}

	output := filter.Apply(input)

	// Verify 50 Hz component is preserved by checking zero crossings
	// A 50 Hz signal should have ~100 zero crossings per second
	crossings := countZeroCrossings(output)
	expectedCrossings := int(50 * 2 * duration) // 2 crossings per cycle
	assert.InDelta(t, expectedCrossings, crossings, 20,
		"Filtered signal should have frequency close to 50 Hz")
}

func TestENFBandpassFilter(t *testing.T) {
	filter, err := ENFBandpassFilter(50.0, 1000.0)
	require.NoError(t, err)
	assert.NotNil(t, filter)
	assert.Equal(t, 4, filter.order)
}

func TestSimpleMovingAverage(t *testing.T) {
	input := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}

	output := SimpleMovingAverage(input, 3)

	assert.Len(t, output, len(input))

	// Check that averaging is working (middle values should be smoothed)
	// With window=3, output[1] should be (1+2+3)/3 = 2
	assert.InDelta(t, 2.0, output[1], 0.1)
}

func TestSimpleMovingAverage_InvalidWindow(t *testing.T) {
	input := []float64{1, 2, 3, 4, 5}

	// Window too large
	output := SimpleMovingAverage(input, 10)
	assert.Equal(t, input, output)

	// Window <= 0
	output = SimpleMovingAverage(input, 0)
	assert.Equal(t, input, output)
}

func TestMedianFilter(t *testing.T) {
	// Signal with an outlier
	input := []float64{1, 2, 100, 4, 5}

	output := MedianFilter(input, 3)

	// The outlier (100) should be replaced with median of neighbors
	assert.Less(t, output[2], 10.0, "Outlier should be removed")
}

func TestMedianFilter_InvalidWindow(t *testing.T) {
	input := []float64{1, 2, 3, 4, 5}

	// Even window (invalid)
	output := MedianFilter(input, 4)
	assert.Equal(t, input, output)

	// Window too large
	output = MedianFilter(input, 10)
	assert.Equal(t, input, output)
}

func TestReverse(t *testing.T) {
	s := []float64{1, 2, 3, 4, 5}
	reverse(s)
	assert.Equal(t, []float64{5, 4, 3, 2, 1}, s)

	// Empty slice
	empty := []float64{}
	reverse(empty)
	assert.Equal(t, []float64{}, empty)

	// Single element
	single := []float64{1}
	reverse(single)
	assert.Equal(t, []float64{1}, single)
}

func TestConvolve(t *testing.T) {
	a := []float64{1, 2, 3}
	b := []float64{4, 5}

	result := convolve(a, b)

	// Convolution of [1,2,3] and [4,5] = [4, 13, 22, 15]
	expected := []float64{4, 13, 22, 15}
	assert.Len(t, result, len(expected))
	for i := range expected {
		assert.InDelta(t, expected[i], result[i], 0.001)
	}
}

func TestSortFloat64s(t *testing.T) {
	s := []float64{5, 2, 8, 1, 9, 3}
	sortFloat64s(s)
	assert.Equal(t, []float64{1, 2, 3, 5, 8, 9}, s)

	// Already sorted
	s = []float64{1, 2, 3}
	sortFloat64s(s)
	assert.Equal(t, []float64{1, 2, 3}, s)

	// Reverse sorted
	s = []float64{3, 2, 1}
	sortFloat64s(s)
	assert.Equal(t, []float64{1, 2, 3}, s)
}

// Helper functions for tests

func signalPower(signal []float64) float64 {
	var sum float64
	for _, v := range signal {
		sum += v * v
	}
	return sum / float64(len(signal))
}

func countZeroCrossings(samples []float64) int {
	crossings := 0
	for i := 1; i < len(samples); i++ {
		if (samples[i-1] >= 0 && samples[i] < 0) || (samples[i-1] < 0 && samples[i] >= 0) {
			crossings++
		}
	}
	return crossings
}

// Benchmark filter application
func BenchmarkButterworthBandpass(b *testing.B) {
	const sampleRate = 1000.0
	const duration = 60.0

	filter, _ := NewButterworthBandpass(50, 2, sampleRate, 4)

	input := make([]float64, int(sampleRate*duration))
	for i := range input {
		t := float64(i) / sampleRate
		input[i] = math.Sin(2*math.Pi*50*t) + 0.1*math.Sin(2*math.Pi*100*t)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		filter.Apply(input)
	}
}

func BenchmarkMedianFilter(b *testing.B) {
	input := make([]float64, 10000)
	for i := range input {
		input[i] = float64(i % 100)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		MedianFilter(input, 5)
	}
}
