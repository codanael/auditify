package enf

import (
	"errors"
	"math"
)

// STFTConfig holds configuration for Short-Time Fourier Transform
type STFTConfig struct {
	WindowSize int     // Number of samples per window (should be power of 2)
	HopSize    int     // Number of samples between windows (typically WindowSize/2)
	SampleRate float64 // Sample rate of input signal
}

// DefaultSTFTConfig returns a default STFT configuration suitable for ENF analysis.
// Uses 8192 sample window (~8 seconds at 1000 Hz) with 50% overlap.
func DefaultSTFTConfig(sampleRate float64) STFTConfig {
	// For ENF at 50 Hz, we need good frequency resolution around 50 Hz
	// Frequency resolution = SampleRate / WindowSize
	// With 8192 samples at 1000 Hz: resolution = 1000/8192 ≈ 0.12 Hz
	windowSize := 8192
	if sampleRate < 1000 {
		// For lower sample rates, use smaller window
		windowSize = 4096
	}

	return STFTConfig{
		WindowSize: windowSize,
		HopSize:    windowSize / 2, // 50% overlap
		SampleRate: sampleRate,
	}
}

// STFTResult contains the results of STFT analysis
type STFTResult struct {
	Magnitude  [][]float64 // [frame][frequency bin] - magnitude spectrum for each frame
	FreqBins   []float64   // Frequency values for each bin
	TimeStamps []float64   // Time in seconds for each frame center
	Config     STFTConfig
}

// STFT computes the Short-Time Fourier Transform of a signal.
// Returns the magnitude spectrum for each time frame.
func STFT(samples []float64, config STFTConfig) (*STFTResult, error) {
	if len(samples) < config.WindowSize {
		return nil, errors.New("input signal too short for STFT")
	}
	if config.WindowSize <= 0 || config.HopSize <= 0 {
		return nil, errors.New("invalid STFT configuration")
	}

	// Create FFT plan
	plan, err := NewFFTPlan(config.WindowSize)
	if err != nil {
		return nil, err
	}
	defer plan.Close()

	// Pre-compute Hamming window
	window := hammingWindow(config.WindowSize)

	// Calculate number of frames
	numFrames := (len(samples) - config.WindowSize) / config.HopSize + 1
	if numFrames <= 0 {
		return nil, errors.New("signal too short for even one frame")
	}

	// Allocate output
	magnitude := make([][]float64, numFrames)
	timeStamps := make([]float64, numFrames)

	// Windowed samples buffer
	windowed := make([]float64, config.WindowSize)

	// Process each frame
	for frame := 0; frame < numFrames; frame++ {
		startSample := frame * config.HopSize

		// Apply window function
		for i := 0; i < config.WindowSize; i++ {
			windowed[i] = samples[startSample+i] * window[i]
		}

		// Compute FFT
		mag, err := plan.ExecuteMagnitude(windowed)
		if err != nil {
			return nil, err
		}

		magnitude[frame] = mag

		// Calculate timestamp for frame center
		centerSample := startSample + config.WindowSize/2
		timeStamps[frame] = float64(centerSample) / config.SampleRate
	}

	// Compute frequency bins
	freqBins := FrequencyBins(config.WindowSize, config.SampleRate)

	return &STFTResult{
		Magnitude:  magnitude,
		FreqBins:   freqBins,
		TimeStamps: timeStamps,
		Config:     config,
	}, nil
}

// hammingWindow generates a Hamming window of the given size.
// w[n] = 0.54 - 0.46 * cos(2*pi*n / (N-1))
func hammingWindow(size int) []float64 {
	window := make([]float64, size)
	for i := 0; i < size; i++ {
		window[i] = 0.54 - 0.46*math.Cos(2*math.Pi*float64(i)/float64(size-1))
	}
	return window
}

// hanningWindow generates a Hanning window of the given size.
// w[n] = 0.5 * (1 - cos(2*pi*n / (N-1)))
func hanningWindow(size int) []float64 {
	window := make([]float64, size)
	for i := 0; i < size; i++ {
		window[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(size-1)))
	}
	return window
}

// GetFrequencyRange extracts magnitude values within a frequency range for all frames.
// Returns the magnitudes and corresponding frequency bins.
func (r *STFTResult) GetFrequencyRange(minFreq, maxFreq float64) ([][]float64, []float64) {
	// Find bin indices for the frequency range
	startBin := -1
	endBin := -1

	for i, f := range r.FreqBins {
		if f >= minFreq && startBin == -1 {
			startBin = i
		}
		if f <= maxFreq {
			endBin = i
		}
	}

	if startBin == -1 || endBin == -1 || startBin > endBin {
		return nil, nil
	}

	// Extract magnitude values in range
	numBins := endBin - startBin + 1
	magnitudes := make([][]float64, len(r.Magnitude))
	freqBins := make([]float64, numBins)

	copy(freqBins, r.FreqBins[startBin:endBin+1])

	for frame := range r.Magnitude {
		magnitudes[frame] = make([]float64, numBins)
		copy(magnitudes[frame], r.Magnitude[frame][startBin:endBin+1])
	}

	return magnitudes, freqBins
}

// ExtractPeakFrequencies extracts the peak frequency within a range for each frame.
// Uses quadratic interpolation for sub-bin resolution.
func (r *STFTResult) ExtractPeakFrequencies(minFreq, maxFreq float64) []float64 {
	peaks := make([]float64, len(r.Magnitude))

	for frame, mag := range r.Magnitude {
		freq, _ := FindPeakFrequencyInterpolated(mag, r.FreqBins, minFreq, maxFreq)
		peaks[frame] = freq
	}

	return peaks
}

// FrequencyResolution returns the frequency resolution in Hz.
func (r *STFTResult) FrequencyResolution() float64 {
	return r.Config.SampleRate / float64(r.Config.WindowSize)
}

// TimeResolution returns the time between frames in seconds.
func (r *STFTResult) TimeResolution() float64 {
	return float64(r.Config.HopSize) / r.Config.SampleRate
}
