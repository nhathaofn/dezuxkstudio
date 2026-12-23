// Package binaries defines the domain models and specifications for external tools (FFmpeg, yt-dlp, etc.).
package binaries

import (
	"regexp"
)

// Supported binary version constants.
const (
	FFmpegVersion     = "7.1"
	FFprobeVersion    = "7.1"
	YtDlpVersion      = "2025.01.26"
	WhisperCppVersion = "1.7.5"
)

// Centralized binary download URL constants.
const (
	FFmpegDownloadURL     = "https://github.com/GyanD/codexffmpeg/releases/download/" + FFmpegVersion + "/ffmpeg-" + FFmpegVersion + "-essentials_build.zip"
	FFprobeDownloadURL    = "https://github.com/GyanD/codexffmpeg/releases/download/" + FFprobeVersion + "/ffmpeg-" + FFprobeVersion + "-essentials_build.zip"
	YtDlpDownloadURL      = "https://github.com/yt-dlp/yt-dlp/releases/download/" + YtDlpVersion + "/yt-dlp.exe"
	WhisperCppDownloadURL = "https://github.com/ggml-org/whisper.cpp/releases/download/v" + WhisperCppVersion + "/whisper-bin-x64.zip"
)

// Verified SHA256 checksums for binary release packages.
// On Windows ARM64, Windows 11 provides native x64 emulation, utilizing the verified x64 release binaries.
const (
	FFmpegSHA256 = "fa7d4d7e795db0e2503f49f105f46ed5852386f0cfdd819899be3b65ebde24fc"
	YtDlpSHA256  = "423eec9b60ab7910d97eb74cdb5daea90128850752d4aad6ccabaf8648d6387c"
)

// Centralized regular expression patterns for version probing.
const (
	FFmpegVersionPattern     = `ffmpeg version ([^\s]+)`
	FFprobeVersionPattern    = `ffprobe version ([^\s]+)`
	YtDlpVersionPattern      = `(\d{4}\.\d{2}\.\d{2}(?:\.\d+)?)`
	WhisperCppVersionPattern = `(?i)(?:whisper(?:\.cpp|-cli)?\s+v?|usage:\s*)(whisper-cli|[0-9]+\.[0-9]+(?:\.[0-9]+)?)`
)

// Centralized regular expression patterns for runner progress and output scraping.
const (
	FFmpegTimePattern    = `time=(\d{2}):(\d{2}):(\d{2}(?:\.\d+)?)`
	FFmpegSpeedPattern   = `speed=\s*([^\s]+)`
	YtDlpProgressPattern = `\[download\]\s+(\d+\.?\d*)%\s+of\s+([^\s]+)\s+at\s+([^\s]+)`
)

// Precompiled regular expressions for version detection and progress parsing.
var (
	FFmpegVersionRe     = regexp.MustCompile(FFmpegVersionPattern)
	FFprobeVersionRe    = regexp.MustCompile(FFprobeVersionPattern)
	YtDlpVersionRe      = regexp.MustCompile(YtDlpVersionPattern)
	WhisperCppVersionRe = regexp.MustCompile(WhisperCppVersionPattern)

	FFmpegTimeRe    = regexp.MustCompile(FFmpegTimePattern)
	FFmpegSpeedRe   = regexp.MustCompile(FFmpegSpeedPattern)
	YtDlpProgressRe = regexp.MustCompile(YtDlpProgressPattern)
)

// Platform identifiers.
const (
	PlatformWindowsAmd64 = "windows_amd64"
	PlatformWindowsArm64 = "windows_arm64"
)

// Archive format identifiers.
const (
	ArchiveFormatZip = "zip"
	ArchiveFormatRaw = "raw"
)

// SupportedPlatforms lists all platform keys currently targeted for automated downloads.
var SupportedPlatforms = []string{
	PlatformWindowsAmd64,
	PlatformWindowsArm64,
}

// ProgressPatterns encapsulates precompiled regular expressions used by process runners for progress tracking.
type ProgressPatterns struct {
	Time     *regexp.Regexp
	Speed    *regexp.Regexp
	Progress *regexp.Regexp
}

// ManifestEntry declares the centralized declarative specification for an external binary tool.
type ManifestEntry struct {
	ID            BinaryID
	Name          string
	Version       string
	Description   string
	Executable    string
	ProbeArgs     []string
	VersionRegex  *regexp.Regexp
	Downloads     map[string]DownloadSpec
	ProgressRegex ProgressPatterns
}

// ExecutableName returns the OS-specific file name (e.g. ffmpeg.exe on Windows).
func (e ManifestEntry) ExecutableName() string {
	return executableName(e.Executable)
}

// CurrentDownloadSpec returns the download specification for the host OS and architecture, if configured.
func (e ManifestEntry) CurrentDownloadSpec() (DownloadSpec, bool) {
	return currentDownloadSpec(e.Downloads)
}

// ExtractVersion parses the version identifier from probe output using the precompiled regex.
func (e ManifestEntry) ExtractVersion(output string) string {
	return extractVersion(e.VersionRegex, "", output)
}

// Manifest is the centralized registry of declarative specifications for all external binaries.
var Manifest = map[BinaryID]ManifestEntry{
	IDFFmpeg: {
		ID:           IDFFmpeg,
		Name:         "FFmpeg",
		Version:      FFmpegVersion,
		Description:  "Universal media converter, transcoder, and video filter engine.",
		Executable:   "ffmpeg",
		ProbeArgs:    []string{"-version"},
		VersionRegex: FFmpegVersionRe,
		Downloads: map[string]DownloadSpec{
			PlatformWindowsAmd64: {
				URL:           FFmpegDownloadURL,
				ArchiveFormat: ArchiveFormatZip,
				ExtractFile:   "bin/ffmpeg.exe",
				SHA256:        FFmpegSHA256,
			},
			PlatformWindowsArm64: {
				URL:           FFmpegDownloadURL,
				ArchiveFormat: ArchiveFormatZip,
				ExtractFile:   "bin/ffmpeg.exe",
				SHA256:        FFmpegSHA256,
			},
		},
		ProgressRegex: ProgressPatterns{
			Time:  FFmpegTimeRe,
			Speed: FFmpegSpeedRe,
		},
	},
	IDFFprobe: {
		ID:           IDFFprobe,
		Name:         "FFprobe",
		Version:      FFprobeVersion,
		Description:  "Multimedia stream analyzer and container metadata extractor.",
		Executable:   "ffprobe",
		ProbeArgs:    []string{"-version"},
		VersionRegex: FFprobeVersionRe,
		Downloads: map[string]DownloadSpec{
			PlatformWindowsAmd64: {
				URL:           FFprobeDownloadURL,
				ArchiveFormat: ArchiveFormatZip,
				ExtractFile:   "bin/ffprobe.exe",
				SHA256:        FFmpegSHA256,
			},
			PlatformWindowsArm64: {
				URL:           FFprobeDownloadURL,
				ArchiveFormat: ArchiveFormatZip,
				ExtractFile:   "bin/ffprobe.exe",
				SHA256:        FFmpegSHA256,
			},
		},
		ProgressRegex: ProgressPatterns{},
	},
	IDYtDlp: {
		ID:           IDYtDlp,
		Name:         "yt-dlp",
		Version:      YtDlpVersion,
		Description:  "Video and audio stream downloader and extractor from web platforms.",
		Executable:   "yt-dlp",
		ProbeArgs:    []string{"--version"},
		VersionRegex: YtDlpVersionRe,
		Downloads: map[string]DownloadSpec{
			PlatformWindowsAmd64: {
				URL:           YtDlpDownloadURL,
				ArchiveFormat: ArchiveFormatRaw,
				ExtractFile:   "yt-dlp.exe",
				SHA256:        YtDlpSHA256,
			},
			PlatformWindowsArm64: {
				URL:           YtDlpDownloadURL,
				ArchiveFormat: ArchiveFormatRaw,
				ExtractFile:   "yt-dlp.exe",
				SHA256:        YtDlpSHA256,
			},
		},
		ProgressRegex: ProgressPatterns{
			Progress: YtDlpProgressRe,
		},
	},
	IDWhisperCpp: {
		ID:           IDWhisperCpp,
		Name:         "whisper.cpp",
		Version:      WhisperCppVersion,
		Description:  "Local GPU/CPU speech-to-text transcription binary (whisper-cli) for word-level editor captions.",
		Executable:   "whisper-cli",
		ProbeArgs:    []string{"--help"},
		VersionRegex: WhisperCppVersionRe,
		Downloads: map[string]DownloadSpec{
			PlatformWindowsAmd64: {
				URL:           WhisperCppDownloadURL,
				ArchiveFormat: ArchiveFormatZip,
				ExtractFile:   "whisper-cli.exe",
				SHA256:        "",
			},
			PlatformWindowsArm64: {
				URL:           WhisperCppDownloadURL,
				ArchiveFormat: ArchiveFormatZip,
				ExtractFile:   "whisper-cli.exe",
				SHA256:        "",
			},
		},
		ProgressRegex: ProgressPatterns{},
	},
}

// GetManifest retrieves a ManifestEntry by its string identifier.
func GetManifest(id string) (ManifestEntry, bool) {
	entry, ok := Manifest[BinaryID(id)]
	return entry, ok
}

// ManifestFor retrieves a ManifestEntry by its typed BinaryID identifier.
func ManifestFor(id BinaryID) (ManifestEntry, bool) {
	entry, ok := Manifest[id]
	return entry, ok
}
