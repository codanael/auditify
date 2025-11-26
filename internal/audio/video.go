package audio

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// SupportedVideoFormats lists video formats we can extract audio from
var SupportedVideoFormats = map[string]bool{
	".mp4":  true,
	".avi":  true,
	".mkv":  true,
	".mov":  true,
	".webm": true,
	".flv":  true,
	".wmv":  true,
	".m4v":  true,
	".3gp":  true,
	".mpeg": true,
	".mpg":  true,
}

// IsVideoFile checks if the file extension indicates a video file
func IsVideoFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return SupportedVideoFormats[ext]
}

// IsAudioFile checks if the file extension indicates an audio file
func IsAudioFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".wav" || ext == ".mp3"
}

// ExtractAudioFromVideo extracts audio from a video file using FFmpeg
// Returns the path to the extracted WAV file
func ExtractAudioFromVideo(videoPath string) (string, error) {
	// Check if FFmpeg is available
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return "", fmt.Errorf("ffmpeg not found in PATH: %w", err)
	}

	// Verify input file exists
	if _, err := os.Stat(videoPath); os.IsNotExist(err) {
		return "", fmt.Errorf("video file not found: %s", videoPath)
	}

	// Create output path (same directory, .wav extension)
	dir := filepath.Dir(videoPath)
	base := filepath.Base(videoPath)
	ext := filepath.Ext(base)
	nameWithoutExt := strings.TrimSuffix(base, ext)
	outputPath := filepath.Join(dir, nameWithoutExt+"_audio.wav")

	// FFmpeg command to extract audio
	// -i: input file
	// -vn: disable video
	// -acodec pcm_s16le: 16-bit PCM audio
	// -ar 44100: 44.1kHz sample rate (good for ENF analysis)
	// -ac 1: mono channel
	// -y: overwrite output file if exists
	cmd := exec.Command("ffmpeg",
		"-i", videoPath,
		"-vn",
		"-acodec", "pcm_s16le",
		"-ar", "44100",
		"-ac", "1",
		"-y",
		outputPath,
	)

	// Capture stderr for error messages
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ffmpeg failed: %w\n%s", err, stderr.String())
	}

	// Verify output was created
	if _, err := os.Stat(outputPath); os.IsNotExist(err) {
		return "", fmt.Errorf("audio extraction failed: output file not created")
	}

	return outputPath, nil
}

// DecodeVideoFile extracts audio from a video file and returns AudioData
func DecodeVideoFile(videoPath string) (*AudioData, error) {
	// Extract audio to WAV
	wavPath, err := ExtractAudioFromVideo(videoPath)
	if err != nil {
		return nil, fmt.Errorf("failed to extract audio: %w", err)
	}

	// Decode the WAV file
	audioData, err := DecodeFile(wavPath)
	if err != nil {
		// Clean up temp file
		os.Remove(wavPath)
		return nil, fmt.Errorf("failed to decode extracted audio: %w", err)
	}

	// Clean up temp WAV file
	os.Remove(wavPath)

	return audioData, nil
}

// DecodeMediaFile decodes either an audio or video file
func DecodeMediaFile(path string) (*AudioData, error) {
	if IsVideoFile(path) {
		return DecodeVideoFile(path)
	}
	if IsAudioFile(path) {
		return DecodeFile(path)
	}
	return nil, fmt.Errorf("unsupported file format: %s", filepath.Ext(path))
}

// GetAudioStreamInfo uses FFprobe to get information about the audio stream
type AudioStreamInfo struct {
	HasAudio   bool
	SampleRate int
	Channels   int
	Duration   float64
	Codec      string
}

// ProbeAudioStream gets audio stream information from a video file
func ProbeAudioStream(path string) (*AudioStreamInfo, error) {
	// Check if FFprobe is available
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return nil, fmt.Errorf("ffprobe not found in PATH: %w", err)
	}

	// Run ffprobe to check for audio streams
	cmd := exec.Command("ffprobe",
		"-v", "quiet",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_name,sample_rate,channels,duration",
		"-of", "csv=p=0",
		path,
	)

	output, err := cmd.Output()
	if err != nil {
		// No audio stream or probe failed
		return &AudioStreamInfo{HasAudio: false}, nil
	}

	// Parse output (format: codec_name,sample_rate,channels,duration)
	info := &AudioStreamInfo{HasAudio: true}
	parts := strings.Split(strings.TrimSpace(string(output)), ",")
	if len(parts) >= 1 {
		info.Codec = parts[0]
	}
	if len(parts) >= 2 {
		fmt.Sscanf(parts[1], "%d", &info.SampleRate)
	}
	if len(parts) >= 3 {
		fmt.Sscanf(parts[2], "%d", &info.Channels)
	}
	if len(parts) >= 4 {
		fmt.Sscanf(parts[3], "%f", &info.Duration)
	}

	return info, nil
}
