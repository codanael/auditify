package audio

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-audio/audio"
	"github.com/go-audio/wav"
)

// AudioData represents decoded audio samples
type AudioData struct {
	Samples    []float64 // Normalized samples in range [-1, 1]
	SampleRate int       // Sample rate in Hz
	Channels   int       // Number of channels
	Duration   float64   // Duration in seconds
}

// Decoder is the interface for audio decoders
type Decoder interface {
	Decode(r io.ReadSeeker) (*AudioData, error)
}

// DecodeFile decodes an audio file and returns the audio data.
// Supports WAV format. MP3 support can be added later.
func DecodeFile(path string) (*AudioData, error) {
	ext := strings.ToLower(filepath.Ext(path))

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}
	defer f.Close()

	switch ext {
	case ".wav":
		return DecodeWAV(f)
	case ".mp3":
		return nil, errors.New("MP3 support not yet implemented")
	default:
		return nil, fmt.Errorf("unsupported audio format: %s", ext)
	}
}

// DecodeWAV decodes a WAV file from a reader
func DecodeWAV(r io.ReadSeeker) (*AudioData, error) {
	decoder := wav.NewDecoder(r)

	if !decoder.IsValidFile() {
		return nil, errors.New("invalid WAV file")
	}

	// Read the entire PCM buffer
	buf, err := decoder.FullPCMBuffer()
	if err != nil {
		return nil, fmt.Errorf("failed to decode WAV: %w", err)
	}

	// Get format information
	format := decoder.Format()
	sampleRate := int(format.SampleRate)
	channels := int(format.NumChannels)
	bitDepth := int(decoder.BitDepth)

	// Convert to float64 samples normalized to [-1, 1]
	samples := convertToFloat64(buf, bitDepth)

	// Convert to mono if stereo
	if channels > 1 {
		samples = toMono(samples, channels)
		channels = 1
	}

	duration := float64(len(samples)) / float64(sampleRate)

	return &AudioData{
		Samples:    samples,
		SampleRate: sampleRate,
		Channels:   channels,
		Duration:   duration,
	}, nil
}

// convertToFloat64 converts integer PCM samples to float64 normalized to [-1, 1]
func convertToFloat64(buf *audio.IntBuffer, bitDepth int) []float64 {
	samples := make([]float64, len(buf.Data))

	// Calculate the maximum value based on bit depth
	var maxVal float64
	switch bitDepth {
	case 8:
		maxVal = 128.0 // 8-bit is unsigned, centered at 128
	case 16:
		maxVal = 32768.0
	case 24:
		maxVal = 8388608.0
	case 32:
		maxVal = 2147483648.0
	default:
		maxVal = float64(int64(1) << (bitDepth - 1))
	}

	for i, v := range buf.Data {
		if bitDepth == 8 {
			// 8-bit WAV is unsigned, convert to signed
			samples[i] = (float64(v) - 128.0) / 128.0
		} else {
			samples[i] = float64(v) / maxVal
		}
	}

	return samples
}

// toMono converts multi-channel audio to mono by averaging channels
func toMono(samples []float64, channels int) []float64 {
	if channels == 1 {
		return samples
	}

	numSamples := len(samples) / channels
	mono := make([]float64, numSamples)

	for i := 0; i < numSamples; i++ {
		var sum float64
		for ch := 0; ch < channels; ch++ {
			sum += samples[i*channels+ch]
		}
		mono[i] = sum / float64(channels)
	}

	return mono
}

// Resample resamples audio data to a new sample rate using linear interpolation.
// For ENF analysis, we typically downsample to a low rate (e.g., 200-1000 Hz)
// after bandpass filtering.
func Resample(data *AudioData, newSampleRate int) *AudioData {
	if data.SampleRate == newSampleRate {
		return data
	}

	ratio := float64(data.SampleRate) / float64(newSampleRate)
	newLen := int(float64(len(data.Samples)) / ratio)
	resampled := make([]float64, newLen)

	for i := 0; i < newLen; i++ {
		// Position in original samples
		pos := float64(i) * ratio
		idx := int(pos)
		frac := pos - float64(idx)

		// Linear interpolation
		if idx+1 < len(data.Samples) {
			resampled[i] = data.Samples[idx]*(1-frac) + data.Samples[idx+1]*frac
		} else {
			resampled[i] = data.Samples[idx]
		}
	}

	return &AudioData{
		Samples:    resampled,
		SampleRate: newSampleRate,
		Channels:   data.Channels,
		Duration:   float64(newLen) / float64(newSampleRate),
	}
}

// GetSegment extracts a segment of audio data from startTime to endTime (in seconds)
func GetSegment(data *AudioData, startTime, endTime float64) (*AudioData, error) {
	if startTime < 0 || endTime > data.Duration || startTime >= endTime {
		return nil, fmt.Errorf("invalid segment range: [%.2f, %.2f] for duration %.2f",
			startTime, endTime, data.Duration)
	}

	startSample := int(startTime * float64(data.SampleRate))
	endSample := int(endTime * float64(data.SampleRate))

	if endSample > len(data.Samples) {
		endSample = len(data.Samples)
	}

	segment := make([]float64, endSample-startSample)
	copy(segment, data.Samples[startSample:endSample])

	return &AudioData{
		Samples:    segment,
		SampleRate: data.SampleRate,
		Channels:   data.Channels,
		Duration:   endTime - startTime,
	}, nil
}
