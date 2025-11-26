package enf

import (
	"errors"
	"math"
)

// ButterworthBandpass represents a Butterworth bandpass filter
type ButterworthBandpass struct {
	b     []float64 // Numerator coefficients
	a     []float64 // Denominator coefficients
	order int
}

// NewButterworthBandpass creates a new Butterworth bandpass filter.
// The filter is designed around a center frequency with a given bandwidth.
// For ENF analysis, typically centerFreq=50 (or 60) Hz with bandwidth of 1-2 Hz.
func NewButterworthBandpass(centerFreq, bandwidth, sampleRate float64, order int) (*ButterworthBandpass, error) {
	if order < 1 || order > 10 {
		return nil, errors.New("filter order must be between 1 and 10")
	}
	if centerFreq <= 0 || bandwidth <= 0 || sampleRate <= 0 {
		return nil, errors.New("frequencies must be positive")
	}
	if centerFreq+bandwidth/2 >= sampleRate/2 {
		return nil, errors.New("filter frequencies must be below Nyquist frequency")
	}

	lowFreq := centerFreq - bandwidth/2
	highFreq := centerFreq + bandwidth/2

	b, a := butterworthBandpassCoeffs(lowFreq, highFreq, sampleRate, order)

	return &ButterworthBandpass{
		b:     b,
		a:     a,
		order: order,
	}, nil
}

// Apply applies the bandpass filter to the input signal.
// Uses zero-phase filtering (forward-backward) for no phase distortion.
func (f *ButterworthBandpass) Apply(input []float64) []float64 {
	// Forward filter
	y := f.filter(input)
	// Reverse the signal
	reverse(y)
	// Backward filter
	y = f.filter(y)
	// Reverse again to get original order
	reverse(y)
	return y
}

// filter applies the IIR filter in one direction
func (f *ButterworthBandpass) filter(input []float64) []float64 {
	n := len(input)
	output := make([]float64, n)

	// Direct Form II implementation
	numOrder := len(f.b)
	denOrder := len(f.a)
	maxOrder := numOrder
	if denOrder > maxOrder {
		maxOrder = denOrder
	}

	// State variables
	x := make([]float64, maxOrder) // Input history
	y := make([]float64, maxOrder) // Output history

	for i := 0; i < n; i++ {
		// Shift history
		for j := maxOrder - 1; j > 0; j-- {
			x[j] = x[j-1]
			y[j] = y[j-1]
		}
		x[0] = input[i]

		// Compute output
		var sum float64
		for j := 0; j < numOrder; j++ {
			sum += f.b[j] * x[j]
		}
		for j := 1; j < denOrder; j++ {
			sum -= f.a[j] * y[j]
		}
		y[0] = sum / f.a[0]
		output[i] = y[0]
	}

	return output
}

// reverse reverses a slice in place
func reverse(s []float64) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

// butterworthBandpassCoeffs computes the filter coefficients for a
// Butterworth bandpass filter using bilinear transform.
func butterworthBandpassCoeffs(lowFreq, highFreq, sampleRate float64, order int) ([]float64, []float64) {
	// For simplicity, we implement a second-order section (biquad) cascade
	// This is more numerically stable than a direct high-order filter

	// Normalize frequencies (0 to 1, where 1 = Nyquist)
	wl := 2 * math.Pi * lowFreq / sampleRate
	wh := 2 * math.Pi * highFreq / sampleRate

	// Pre-warp frequencies for bilinear transform
	wl = math.Tan(wl / 2)
	wh = math.Tan(wh / 2)

	// Bandwidth and center frequency in warped domain
	bw := wh - wl
	w0 := math.Sqrt(wl * wh)

	// For a second-order bandpass (order=2), we compute coefficients directly
	// Higher orders are cascaded second-order sections

	if order == 2 {
		return biquadBandpass(w0, bw)
	}

	// For higher orders, cascade multiple biquads
	// This is a simplified implementation using repeated 2nd order sections
	b, a := biquadBandpass(w0, bw)

	// Cascade additional sections for higher order
	for i := 2; i < order; i += 2 {
		b2, a2 := biquadBandpass(w0, bw)
		b = convolve(b, b2)
		a = convolve(a, a2)
	}

	return b, a
}

// biquadBandpass computes second-order bandpass filter coefficients
func biquadBandpass(w0, bw float64) ([]float64, []float64) {
	// Quality factor
	Q := w0 / bw

	// Alpha parameter
	alpha := math.Sin(2*math.Atan(w0)) / (2 * Q)

	// Normalize to get bilinear transform coefficients
	w0sq := w0 * w0
	denom := 1 + alpha + w0sq

	b := []float64{
		alpha / denom,
		0,
		-alpha / denom,
	}

	a := []float64{
		1,
		2 * (w0sq - 1) / denom,
		(1 - alpha + w0sq) / denom,
	}

	return b, a
}

// convolve performs convolution of two sequences (polynomial multiplication)
func convolve(a, b []float64) []float64 {
	n := len(a) + len(b) - 1
	result := make([]float64, n)

	for i := 0; i < len(a); i++ {
		for j := 0; j < len(b); j++ {
			result[i+j] += a[i] * b[j]
		}
	}

	return result
}

// ENFBandpassFilter creates a bandpass filter optimized for ENF extraction.
// For 50 Hz grids (Europe), pass frequencies from 49.5 to 50.5 Hz.
// For 60 Hz grids (Americas), pass frequencies from 59.5 to 60.5 Hz.
func ENFBandpassFilter(nominalFreq, sampleRate float64) (*ButterworthBandpass, error) {
	bandwidth := 1.0 // 1 Hz bandwidth (±0.5 Hz around nominal)
	order := 4       // 4th order for good selectivity

	return NewButterworthBandpass(nominalFreq, bandwidth, sampleRate, order)
}

// SimpleMovingAverage applies a simple moving average filter
func SimpleMovingAverage(input []float64, windowSize int) []float64 {
	if windowSize <= 0 || windowSize > len(input) {
		return input
	}

	output := make([]float64, len(input))
	var sum float64

	// Initialize sum for first window
	for i := 0; i < windowSize; i++ {
		sum += input[i]
	}
	output[windowSize/2] = sum / float64(windowSize)

	// Sliding window
	for i := windowSize; i < len(input); i++ {
		sum += input[i] - input[i-windowSize]
		output[i-windowSize/2] = sum / float64(windowSize)
	}

	// Handle edges (copy input values)
	for i := 0; i < windowSize/2; i++ {
		output[i] = input[i]
	}
	for i := len(input) - windowSize/2; i < len(input); i++ {
		output[i] = input[i]
	}

	return output
}

// MedianFilter applies a median filter to smooth the signal
func MedianFilter(input []float64, windowSize int) []float64 {
	if windowSize <= 0 || windowSize > len(input) || windowSize%2 == 0 {
		return input
	}

	output := make([]float64, len(input))
	halfWindow := windowSize / 2

	for i := range input {
		start := i - halfWindow
		end := i + halfWindow + 1

		if start < 0 {
			start = 0
		}
		if end > len(input) {
			end = len(input)
		}

		// Get window values
		window := make([]float64, end-start)
		copy(window, input[start:end])

		// Find median (simple sort for small windows)
		sortFloat64s(window)
		output[i] = window[len(window)/2]
	}

	return output
}

// sortFloat64s sorts a slice of float64 in place (simple insertion sort for small arrays)
func sortFloat64s(s []float64) {
	for i := 1; i < len(s); i++ {
		key := s[i]
		j := i - 1
		for j >= 0 && s[j] > key {
			s[j+1] = s[j]
			j--
		}
		s[j+1] = key
	}
}
