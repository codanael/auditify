package enf

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewFFTPlan(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{"power of 2", 1024, false},
		{"non-power of 2", 1000, false},
		{"small size", 8, false},
		{"zero size", 0, true},
		{"negative size", -1, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, err := NewFFTPlan(tt.size)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			defer plan.Close()

			assert.Equal(t, tt.size, plan.Size())
			assert.Equal(t, tt.size/2+1, plan.OutputSize())
		})
	}
}

func TestFFTPlan_Execute(t *testing.T) {
	const size = 1024
	plan, err := NewFFTPlan(size)
	require.NoError(t, err)
	defer plan.Close()

	// Test with DC signal (all ones)
	input := make([]float64, size)
	for i := range input {
		input[i] = 1.0
	}

	output, err := plan.Execute(input)
	require.NoError(t, err)
	assert.Len(t, output, plan.OutputSize())

	// DC component should be dominant
	assert.Greater(t, output[0], output[1])
}

func TestFFTPlan_ExecuteWithSine(t *testing.T) {
	const size = 1024
	const sampleRate = 1000.0 // 1000 Hz
	const signalFreq = 50.0   // 50 Hz signal

	plan, err := NewFFTPlan(size)
	require.NoError(t, err)
	defer plan.Close()

	// Generate a 50 Hz sine wave
	input := make([]float64, size)
	for i := range input {
		t := float64(i) / sampleRate
		input[i] = math.Sin(2 * math.Pi * signalFreq * t)
	}

	output, err := plan.Execute(input)
	require.NoError(t, err)

	// Find the bin corresponding to 50 Hz
	freqBins := FrequencyBins(size, sampleRate)
	expectedBin := int(math.Round(signalFreq * float64(size) / sampleRate))

	// The peak should be at or near the expected bin
	maxIdx := 0
	maxVal := output[0]
	for i, v := range output {
		if v > maxVal {
			maxVal = v
			maxIdx = i
		}
	}

	assert.InDelta(t, expectedBin, maxIdx, 1, "Peak should be at 50 Hz bin")
	t.Logf("Peak at bin %d (%.2f Hz), expected bin %d (%.2f Hz)",
		maxIdx, freqBins[maxIdx], expectedBin, freqBins[expectedBin])
}

func TestFFT_OneShot(t *testing.T) {
	const size = 256

	input := make([]float64, size)
	for i := range input {
		input[i] = float64(i % 10)
	}

	output, err := FFT(input)
	require.NoError(t, err)
	assert.Len(t, output, size/2+1)
}

func TestFrequencyBins(t *testing.T) {
	bins := FrequencyBins(1024, 1000.0)

	assert.Len(t, bins, 513) // 1024/2 + 1
	assert.Equal(t, 0.0, bins[0])
	assert.InDelta(t, 500.0, bins[512], 0.01) // Nyquist frequency
	assert.InDelta(t, 1000.0/1024.0, bins[1], 0.001) // Frequency resolution
}

func TestFindPeakFrequency(t *testing.T) {
	const size = 1024
	const sampleRate = 1000.0
	const signalFreq = 50.0

	plan, err := NewFFTPlan(size)
	require.NoError(t, err)
	defer plan.Close()

	// Generate a 50 Hz sine wave
	input := make([]float64, size)
	for i := range input {
		t := float64(i) / sampleRate
		input[i] = math.Sin(2 * math.Pi * signalFreq * t)
	}

	magnitude, err := plan.Execute(input)
	require.NoError(t, err)

	freqBins := FrequencyBins(size, sampleRate)

	// Find peak in 40-60 Hz range
	freq, _ := FindPeakFrequency(magnitude, freqBins, 40.0, 60.0)
	assert.InDelta(t, signalFreq, freq, 2.0, "Peak should be near 50 Hz")
}

func TestFindPeakFrequencyInterpolated(t *testing.T) {
	const size = 1024
	const sampleRate = 1000.0
	const signalFreq = 50.123 // Non-bin-aligned frequency

	plan, err := NewFFTPlan(size)
	require.NoError(t, err)
	defer plan.Close()

	// Generate a sine wave at a non-bin-aligned frequency
	input := make([]float64, size)
	for i := range input {
		t := float64(i) / sampleRate
		input[i] = math.Sin(2 * math.Pi * signalFreq * t)
	}

	magnitude, err := plan.Execute(input)
	require.NoError(t, err)

	freqBins := FrequencyBins(size, sampleRate)

	// Find peak with interpolation
	freqInterp, _ := FindPeakFrequencyInterpolated(magnitude, freqBins, 40.0, 60.0)

	// Find peak without interpolation
	freqRaw, _ := FindPeakFrequency(magnitude, freqBins, 40.0, 60.0)

	t.Logf("Actual: %.3f Hz, Interpolated: %.3f Hz, Raw: %.3f Hz",
		signalFreq, freqInterp, freqRaw)

	// Interpolated should be closer to actual frequency
	assert.InDelta(t, signalFreq, freqInterp, 0.5, "Interpolated peak should be very close to actual")
}

func TestQuadraticInterpolation(t *testing.T) {
	// Test with a symmetric peak (offset should be 0)
	symmetric := []float64{1.0, 2.0, 3.0, 2.0, 1.0}
	offset := QuadraticInterpolation(symmetric, 2)
	assert.InDelta(t, 0.0, offset, 0.01)

	// Test with asymmetric peak (offset should be non-zero)
	asymmetric := []float64{1.0, 2.0, 3.0, 2.5, 1.0}
	offset = QuadraticInterpolation(asymmetric, 2)
	assert.Greater(t, offset, 0.0, "Peak should be shifted right")
}

func TestFFTPlan_WrongInputSize(t *testing.T) {
	plan, err := NewFFTPlan(1024)
	require.NoError(t, err)
	defer plan.Close()

	input := make([]float64, 512) // Wrong size
	_, err = plan.Execute(input)
	assert.Error(t, err)
}

// Benchmark FFT execution
func BenchmarkFFT_1024(b *testing.B) {
	plan, _ := NewFFTPlan(1024)
	defer plan.Close()

	input := make([]float64, 1024)
	for i := range input {
		input[i] = float64(i)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		plan.Execute(input)
	}
}

func BenchmarkFFT_8192(b *testing.B) {
	plan, _ := NewFFTPlan(8192)
	defer plan.Close()

	input := make([]float64, 8192)
	for i := range input {
		input[i] = float64(i)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		plan.Execute(input)
	}
}
