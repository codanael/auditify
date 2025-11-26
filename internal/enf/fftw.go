package enf

/*
#cgo LDFLAGS: -lfftw3 -lm
#include <fftw3.h>
#include <stdlib.h>

// Wrapper struct to hold FFTW plan and buffers
typedef struct {
    fftw_plan plan;
    double *in;
    fftw_complex *out;
    int n;
} fft_plan_t;

// Create a new FFT plan for real-to-complex transform
fft_plan_t* fft_plan_new(int n) {
    fft_plan_t *p = (fft_plan_t*)malloc(sizeof(fft_plan_t));
    if (!p) return NULL;

    p->n = n;
    p->in = (double*)fftw_malloc(sizeof(double) * n);
    p->out = (fftw_complex*)fftw_malloc(sizeof(fftw_complex) * (n/2 + 1));

    if (!p->in || !p->out) {
        if (p->in) fftw_free(p->in);
        if (p->out) fftw_free(p->out);
        free(p);
        return NULL;
    }

    p->plan = fftw_plan_dft_r2c_1d(n, p->in, p->out, FFTW_ESTIMATE);
    return p;
}

// Free the FFT plan and buffers
void fft_plan_free(fft_plan_t *p) {
    if (p) {
        fftw_destroy_plan(p->plan);
        fftw_free(p->in);
        fftw_free(p->out);
        free(p);
    }
}

// Execute FFT and return magnitude spectrum
void fft_execute(fft_plan_t *p, double *input, double *magnitude) {
    int i;
    int out_len = p->n / 2 + 1;

    // Copy input data
    for (i = 0; i < p->n; i++) {
        p->in[i] = input[i];
    }

    // Execute FFT
    fftw_execute(p->plan);

    // Compute magnitude spectrum
    for (i = 0; i < out_len; i++) {
        double re = p->out[i][0];
        double im = p->out[i][1];
        magnitude[i] = re * re + im * im; // Power spectrum (magnitude squared)
    }
}

// Get output length for a given input size
int fft_output_len(int n) {
    return n / 2 + 1;
}
*/
import "C"
import (
	"errors"
	"math"
	"unsafe"
)

// FFTPlan wraps an FFTW plan for efficient repeated FFT operations
type FFTPlan struct {
	plan *C.fft_plan_t
	n    int
}

// NewFFTPlan creates a new FFT plan for the given input size.
// The input size should be a power of 2 for best performance.
func NewFFTPlan(n int) (*FFTPlan, error) {
	if n <= 0 {
		return nil, errors.New("FFT size must be positive")
	}

	plan := C.fft_plan_new(C.int(n))
	if plan == nil {
		return nil, errors.New("failed to create FFTW plan")
	}

	return &FFTPlan{
		plan: plan,
		n:    n,
	}, nil
}

// Close frees the FFTW plan and associated buffers
func (p *FFTPlan) Close() {
	if p.plan != nil {
		C.fft_plan_free(p.plan)
		p.plan = nil
	}
}

// Size returns the input size of the FFT
func (p *FFTPlan) Size() int {
	return p.n
}

// OutputSize returns the size of the magnitude spectrum output
func (p *FFTPlan) OutputSize() int {
	return p.n/2 + 1
}

// Execute performs the FFT on the input data and returns the magnitude spectrum.
// Input must have exactly Size() elements.
// Output will have OutputSize() elements (power spectrum, magnitude squared).
func (p *FFTPlan) Execute(input []float64) ([]float64, error) {
	if len(input) != p.n {
		return nil, errors.New("input size does not match plan size")
	}

	outLen := p.OutputSize()
	magnitude := make([]float64, outLen)

	// Convert Go slice to C array
	inputPtr := (*C.double)(unsafe.Pointer(&input[0]))
	magnitudePtr := (*C.double)(unsafe.Pointer(&magnitude[0]))

	C.fft_execute(p.plan, inputPtr, magnitudePtr)

	return magnitude, nil
}

// ExecuteMagnitude performs the FFT and returns the magnitude (not squared).
// This is more commonly used for spectrum visualization.
func (p *FFTPlan) ExecuteMagnitude(input []float64) ([]float64, error) {
	power, err := p.Execute(input)
	if err != nil {
		return nil, err
	}

	// Convert power spectrum to magnitude
	for i := range power {
		power[i] = math.Sqrt(power[i])
	}

	return power, nil
}

// FFT performs a one-shot FFT on the input data.
// For repeated FFTs of the same size, use FFTPlan for better performance.
func FFT(input []float64) ([]float64, error) {
	plan, err := NewFFTPlan(len(input))
	if err != nil {
		return nil, err
	}
	defer plan.Close()

	return plan.Execute(input)
}

// FrequencyBins returns the frequency values for each FFT bin given the sample rate.
func FrequencyBins(fftSize int, sampleRate float64) []float64 {
	bins := make([]float64, fftSize/2+1)
	for i := range bins {
		bins[i] = float64(i) * sampleRate / float64(fftSize)
	}
	return bins
}

// FindPeakFrequency finds the frequency with maximum magnitude in the given range.
// Returns the frequency and its magnitude.
func FindPeakFrequency(magnitude []float64, freqBins []float64, minFreq, maxFreq float64) (freq, mag float64) {
	maxMag := -1.0
	maxIdx := -1

	for i, f := range freqBins {
		if f >= minFreq && f <= maxFreq {
			if magnitude[i] > maxMag {
				maxMag = magnitude[i]
				maxIdx = i
			}
		}
	}

	if maxIdx < 0 {
		return 0, 0
	}

	return freqBins[maxIdx], magnitude[maxIdx]
}

// QuadraticInterpolation performs quadratic interpolation around a peak
// to get sub-bin frequency resolution.
// Returns the interpolated frequency offset from the peak bin.
func QuadraticInterpolation(magnitude []float64, peakIdx int) float64 {
	if peakIdx <= 0 || peakIdx >= len(magnitude)-1 {
		return 0
	}

	alpha := magnitude[peakIdx-1]
	beta := magnitude[peakIdx]
	gamma := magnitude[peakIdx+1]

	// Quadratic interpolation formula
	// p = 0.5 * (alpha - gamma) / (alpha - 2*beta + gamma)
	denom := alpha - 2*beta + gamma
	if math.Abs(denom) < 1e-10 {
		return 0
	}

	return 0.5 * (alpha - gamma) / denom
}

// FindPeakFrequencyInterpolated finds the peak frequency with sub-bin resolution
// using quadratic interpolation.
func FindPeakFrequencyInterpolated(magnitude []float64, freqBins []float64, minFreq, maxFreq float64) (freq, mag float64) {
	maxMag := -1.0
	maxIdx := -1

	for i, f := range freqBins {
		if f >= minFreq && f <= maxFreq {
			if magnitude[i] > maxMag {
				maxMag = magnitude[i]
				maxIdx = i
			}
		}
	}

	if maxIdx < 0 {
		return 0, 0
	}

	// Apply quadratic interpolation
	offset := QuadraticInterpolation(magnitude, maxIdx)
	binWidth := freqBins[1] - freqBins[0] // Frequency resolution

	return freqBins[maxIdx] + offset*binWidth, magnitude[maxIdx]
}
