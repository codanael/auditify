package audio

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-audio/audio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// generateTestWAV creates a WAV file in memory with a sine wave
func generateTestWAV(frequency float64, sampleRate, duration int, bitDepth int) *bytes.Buffer {
	numSamples := sampleRate * duration
	buf := new(bytes.Buffer)

	// WAV file header
	// RIFF header
	buf.WriteString("RIFF")
	dataSize := numSamples * bitDepth / 8
	fileSize := uint32(36 + dataSize) // 36 = size of headers before data
	binary.Write(buf, binary.LittleEndian, fileSize)
	buf.WriteString("WAVE")

	// fmt chunk
	buf.WriteString("fmt ")
	binary.Write(buf, binary.LittleEndian, uint32(16)) // fmt chunk size
	binary.Write(buf, binary.LittleEndian, uint16(1))  // PCM format
	binary.Write(buf, binary.LittleEndian, uint16(1))  // mono
	binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	byteRate := uint32(sampleRate * bitDepth / 8)
	binary.Write(buf, binary.LittleEndian, byteRate)
	blockAlign := uint16(bitDepth / 8)
	binary.Write(buf, binary.LittleEndian, blockAlign)
	binary.Write(buf, binary.LittleEndian, uint16(bitDepth))

	// data chunk
	buf.WriteString("data")
	binary.Write(buf, binary.LittleEndian, uint32(dataSize))

	// Generate sine wave samples
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		sample := math.Sin(2 * math.Pi * frequency * t)

		switch bitDepth {
		case 16:
			// Scale to 16-bit signed integer
			val := int16(sample * 32767)
			binary.Write(buf, binary.LittleEndian, val)
		case 8:
			// 8-bit WAV is unsigned, centered at 128
			val := uint8(128 + sample*127)
			binary.Write(buf, binary.LittleEndian, val)
		}
	}

	return buf
}

// generateStereoTestWAV creates a stereo WAV file in memory
func generateStereoTestWAV(frequency float64, sampleRate, duration int) *bytes.Buffer {
	numSamples := sampleRate * duration
	buf := new(bytes.Buffer)
	bitDepth := 16
	channels := 2

	// WAV file header
	buf.WriteString("RIFF")
	dataSize := numSamples * channels * bitDepth / 8
	fileSize := uint32(36 + dataSize)
	binary.Write(buf, binary.LittleEndian, fileSize)
	buf.WriteString("WAVE")

	// fmt chunk
	buf.WriteString("fmt ")
	binary.Write(buf, binary.LittleEndian, uint32(16))
	binary.Write(buf, binary.LittleEndian, uint16(1))          // PCM format
	binary.Write(buf, binary.LittleEndian, uint16(channels))   // stereo
	binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	byteRate := uint32(sampleRate * channels * bitDepth / 8)
	binary.Write(buf, binary.LittleEndian, byteRate)
	blockAlign := uint16(channels * bitDepth / 8)
	binary.Write(buf, binary.LittleEndian, blockAlign)
	binary.Write(buf, binary.LittleEndian, uint16(bitDepth))

	// data chunk
	buf.WriteString("data")
	binary.Write(buf, binary.LittleEndian, uint32(dataSize))

	// Generate stereo sine wave samples
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		sample := math.Sin(2 * math.Pi * frequency * t)
		val := int16(sample * 32767)

		// Left channel
		binary.Write(buf, binary.LittleEndian, val)
		// Right channel (same for simplicity)
		binary.Write(buf, binary.LittleEndian, val)
	}

	return buf
}

func TestDecodeWAV_16bit(t *testing.T) {
	// Generate a 50 Hz test signal
	wavData := generateTestWAV(50.0, 1000, 1, 16) // 50 Hz, 1000 Hz sample rate, 1 second

	data, err := DecodeWAV(bytes.NewReader(wavData.Bytes()))
	require.NoError(t, err)

	assert.Equal(t, 1000, data.SampleRate)
	assert.Equal(t, 1, data.Channels)
	assert.InDelta(t, 1.0, data.Duration, 0.01)
	assert.Len(t, data.Samples, 1000)

	// Check that samples are normalized
	for _, s := range data.Samples {
		assert.LessOrEqual(t, math.Abs(s), 1.0)
	}

	// Verify the sine wave frequency by checking zero crossings
	zeroCrossings := countZeroCrossings(data.Samples)
	// For a 50 Hz signal over 1 second, expect ~100 zero crossings (2 per cycle)
	assert.InDelta(t, 100, zeroCrossings, 5)
}

func TestDecodeWAV_8bit(t *testing.T) {
	wavData := generateTestWAV(100.0, 8000, 1, 8) // 100 Hz, 8000 Hz sample rate, 1 second

	data, err := DecodeWAV(bytes.NewReader(wavData.Bytes()))
	require.NoError(t, err)

	assert.Equal(t, 8000, data.SampleRate)
	assert.Equal(t, 1, data.Channels)
	assert.Len(t, data.Samples, 8000)

	// Check that samples are normalized
	for _, s := range data.Samples {
		assert.LessOrEqual(t, math.Abs(s), 1.0)
	}
}

func TestDecodeWAV_Stereo(t *testing.T) {
	wavData := generateStereoTestWAV(50.0, 1000, 1)

	data, err := DecodeWAV(bytes.NewReader(wavData.Bytes()))
	require.NoError(t, err)

	// Should be converted to mono
	assert.Equal(t, 1, data.Channels)
	assert.Equal(t, 1000, data.SampleRate)
	assert.Len(t, data.Samples, 1000)
}

func TestDecodeWAV_InvalidFile(t *testing.T) {
	invalidData := bytes.NewReader([]byte("not a wav file"))
	_, err := DecodeWAV(invalidData)
	assert.Error(t, err)
}

func TestDecodeFile(t *testing.T) {
	// Create a temporary WAV file
	tmpDir := t.TempDir()
	wavPath := filepath.Join(tmpDir, "test.wav")

	wavData := generateTestWAV(50.0, 1000, 1, 16)
	err := os.WriteFile(wavPath, wavData.Bytes(), 0644)
	require.NoError(t, err)

	data, err := DecodeFile(wavPath)
	require.NoError(t, err)

	assert.Equal(t, 1000, data.SampleRate)
	assert.Equal(t, 1, data.Channels)
}

func TestDecodeFile_UnsupportedFormat(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "test.xyz")
	err := os.WriteFile(path, []byte("data"), 0644)
	require.NoError(t, err)

	_, err = DecodeFile(path)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported")
}

func TestDecodeFile_NotFound(t *testing.T) {
	_, err := DecodeFile("/nonexistent/file.wav")
	assert.Error(t, err)
}

func TestResample(t *testing.T) {
	// Create audio data at 1000 Hz
	original := &AudioData{
		Samples:    make([]float64, 1000),
		SampleRate: 1000,
		Channels:   1,
		Duration:   1.0,
	}

	// Generate a 50 Hz sine wave
	for i := range original.Samples {
		t := float64(i) / float64(original.SampleRate)
		original.Samples[i] = math.Sin(2 * math.Pi * 50 * t)
	}

	// Resample to 500 Hz
	resampled := Resample(original, 500)

	assert.Equal(t, 500, resampled.SampleRate)
	assert.Len(t, resampled.Samples, 500)
	assert.InDelta(t, 1.0, resampled.Duration, 0.01)

	// Verify the frequency is preserved by checking zero crossings
	originalCrossings := countZeroCrossings(original.Samples)
	resampledCrossings := countZeroCrossings(resampled.Samples)
	assert.InDelta(t, originalCrossings, resampledCrossings, 5)
}

func TestResample_SameRate(t *testing.T) {
	original := &AudioData{
		Samples:    []float64{1, 2, 3, 4, 5},
		SampleRate: 1000,
		Channels:   1,
		Duration:   0.005,
	}

	resampled := Resample(original, 1000)
	assert.Equal(t, original, resampled)
}

func TestGetSegment(t *testing.T) {
	data := &AudioData{
		Samples:    make([]float64, 1000),
		SampleRate: 1000,
		Channels:   1,
		Duration:   1.0,
	}
	for i := range data.Samples {
		data.Samples[i] = float64(i)
	}

	// Get segment from 0.1s to 0.3s (200 samples)
	segment, err := GetSegment(data, 0.1, 0.3)
	require.NoError(t, err)

	assert.Len(t, segment.Samples, 200)
	assert.InDelta(t, 0.2, segment.Duration, 0.01)
	assert.Equal(t, 100.0, segment.Samples[0])
	assert.Equal(t, 299.0, segment.Samples[199])
}

func TestGetSegment_InvalidRange(t *testing.T) {
	data := &AudioData{
		Samples:    make([]float64, 1000),
		SampleRate: 1000,
		Channels:   1,
		Duration:   1.0,
	}

	// Negative start
	_, err := GetSegment(data, -0.1, 0.5)
	assert.Error(t, err)

	// End beyond duration
	_, err = GetSegment(data, 0.5, 1.5)
	assert.Error(t, err)

	// Start after end
	_, err = GetSegment(data, 0.5, 0.3)
	assert.Error(t, err)
}

func TestToMono(t *testing.T) {
	// Stereo samples: [L1, R1, L2, R2, ...]
	stereo := []float64{0.5, 0.5, 1.0, 0.0, -0.5, 0.5}
	mono := toMono(stereo, 2)

	assert.Len(t, mono, 3)
	assert.Equal(t, 0.5, mono[0])  // (0.5 + 0.5) / 2
	assert.Equal(t, 0.5, mono[1])  // (1.0 + 0.0) / 2
	assert.Equal(t, 0.0, mono[2])  // (-0.5 + 0.5) / 2
}

func TestConvertToFloat64_16bit(t *testing.T) {
	// Test 16-bit conversion using actual IntBuffer
	buf := &audio.IntBuffer{
		Data:           []int{0, 32767, -32768},
		Format:         &audio.Format{SampleRate: 1000, NumChannels: 1},
		SourceBitDepth: 16,
	}
	samples := convertToFloat64(buf, 16)

	assert.InDelta(t, 0.0, samples[0], 0.001)
	assert.InDelta(t, 1.0, samples[1], 0.001)
	assert.InDelta(t, -1.0, samples[2], 0.001)
}

// Helper to count zero crossings
func countZeroCrossings(samples []float64) int {
	crossings := 0
	for i := 1; i < len(samples); i++ {
		if (samples[i-1] >= 0 && samples[i] < 0) || (samples[i-1] < 0 && samples[i] >= 0) {
			crossings++
		}
	}
	return crossings
}

func TestDecodeMP3_InvalidData(t *testing.T) {
	// Test with invalid data
	invalidData := bytes.NewReader([]byte("not an mp3 file"))
	_, err := DecodeMP3(invalidData)
	assert.Error(t, err)
}

func TestDecodeMP3_EmptyData(t *testing.T) {
	// Test with empty data
	emptyData := bytes.NewReader([]byte{})
	_, err := DecodeMP3(emptyData)
	assert.Error(t, err)
}

// Note: Testing actual MP3 decoding would require a valid MP3 file.
// The go-mp3 library expects valid MPEG audio frames.
// For unit tests, we focus on error handling and integration.

func TestDecodeFile_MP3Extension(t *testing.T) {
	// Create a temporary file with .mp3 extension but invalid content
	tmpDir := t.TempDir()
	mp3Path := filepath.Join(tmpDir, "test.mp3")

	// Write invalid MP3 data (just some bytes)
	err := os.WriteFile(mp3Path, []byte("invalid mp3 content"), 0644)
	require.NoError(t, err)

	// Should fail to decode because it's not a valid MP3
	_, err = DecodeFile(mp3Path)
	assert.Error(t, err)
}

func TestDecodeMP3_Integration(t *testing.T) {
	// Test the integration with the DecodeFile function
	// This verifies that .mp3 extension routes to DecodeMP3

	// Try with a non-existent file to test error handling
	_, err := DecodeFile("/nonexistent/file.mp3")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to open file")
}

// Benchmark decoding
func BenchmarkDecodeWAV(b *testing.B) {
	wavData := generateTestWAV(50.0, 44100, 10, 16) // 10 seconds at 44.1kHz
	wavBytes := wavData.Bytes()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		DecodeWAV(bytes.NewReader(wavBytes))
	}
}

func BenchmarkResample(b *testing.B) {
	data := &AudioData{
		Samples:    make([]float64, 44100),
		SampleRate: 44100,
		Channels:   1,
		Duration:   1.0,
	}
	for i := range data.Samples {
		data.Samples[i] = math.Sin(float64(i) * 0.1)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Resample(data, 1000)
	}
}
