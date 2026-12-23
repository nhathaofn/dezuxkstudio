// Package runner manages the lifecycle, execution, and output streaming of external CLI processes.
package runner

import (
	"app/internal/resources"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"app/internal/domain/binaries"
	"app/internal/proc"
	"app/internal/progress"
	"app/internal/safego"
)

// ProgressCallback receives percentage (0-100) and an optional status message.
type ProgressCallback func(percent float64, message string)

// LineParser parses a line from stdout/stderr and extracts progress if present.
type LineParser interface {
	ParseLine(line string) (percent float64, message string, ok bool)
}

const (
	// defaultMaxStdoutBytes caps retained stdout in RunResult to prevent OOM on chatty CLIs.
	defaultMaxStdoutBytes = 16 << 20
	// defaultMaxStderrBytes caps retained stderr in RunResult.
	defaultMaxStderrBytes = 2 << 20
)

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuffer) WriteLine(line string) {
	if c.limit <= 0 || c.truncated {
		return
	}
	need := len(line) + 1
	if c.buf.Len()+need > c.limit {
		avail := c.limit - c.buf.Len()
		if avail > 0 && avail < len(line) {
			c.buf.WriteString(line[:avail])
		}
		c.buf.WriteString("\n...[truncated]\n")
		c.truncated = true
		return
	}
	c.buf.WriteString(line)
	c.buf.WriteByte('\n')
}

func (c *cappedBuffer) String() string { return c.buf.String() }

// RunOptions configures process execution.
type RunOptions struct {
	Dir            string
	Env            []string
	OnStdoutLine   func(line string)
	OnStderrLine   func(line string)
	ProgressParser LineParser
	// OnProgress overrides where parsed progress goes; nil sends it to ctx's progress sink.
	OnProgress     ProgressCallback
	MaxStdoutBytes int
	MaxStderrBytes int
}

// RunResult holds the output and exit status of a command execution.
type RunResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Run executes a command with default options and returns its output.
func Run(ctx context.Context, executable string, args ...string) (*RunResult, error) {
	return RunWithOptions(ctx, executable, args, RunOptions{})
}

// RunWithOptions executes a command with full lifecycle management, line streaming, and cancellation.
func RunWithOptions(ctx context.Context, executable string, args []string, opts RunOptions) (*RunResult, error) {
	if cost, ok := resources.FFmpegCost(executable, args); ok {
		release, err := resources.App.Acquire(ctx, cost)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	// Same process setup as every other external tool (no console window, own process group,
	// .cmd/.bat support); runner itself stops the tree when ctx ends.
	if opts.ProgressParser != nil && opts.OnProgress == nil {
		opts.OnProgress = progress.Func(ctx)
	}
	cmd := proc.Command(context.Background(), executable, args...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	if len(opts.Env) > 0 {
		cmd.Env = opts.Env
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("runner: stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("runner: stderr pipe: %w", err)
	}

	if err := proc.Start(cmd); err != nil {
		return nil, fmt.Errorf("runner: start %s: %w", executable, err)
	}
	defer proc.Release(cmd)

	maxOut := opts.MaxStdoutBytes
	if maxOut <= 0 {
		maxOut = defaultMaxStdoutBytes
	}
	maxErr := opts.MaxStderrBytes
	if maxErr <= 0 {
		maxErr = defaultMaxStderrBytes
	}
	stdoutBuf := cappedBuffer{limit: maxOut}
	stderrBuf := cappedBuffer{limit: maxErr}
	var wg sync.WaitGroup

	readLines := func(r io.Reader, buf *cappedBuffer, onLine func(string), checkProgress bool) error {
		defer func() {
			_, _ = io.Copy(io.Discard, r)
		}()

		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
		// Custom split that handles both \n and \r (progress indicators like yt-dlp or ffmpeg often use \r)
		scanner.Split(scanLinesOrCarriageReturn)
		for scanner.Scan() {
			line := scanner.Text()
			buf.WriteLine(line)

			if onLine != nil {
				onLine(line)
			}
			if checkProgress && opts.ProgressParser != nil && opts.OnProgress != nil {
				if pct, msg, ok := opts.ProgressParser.ParseLine(line); ok {
					opts.OnProgress(pct, msg)
				}
			}
		}
		if err := scanner.Err(); err != nil {
			return fmt.Errorf("scanner error: %w", err)
		}
		return nil
	}

	var stdoutErr, stderrErr error
	wg.Add(2)
	// wg.Done must run AFTER the error is stored: wg.Wait (then <-done) is what makes
	// stdoutErr/stderrErr safe to read below. Deferring Done inside readLines released the
	// waiter before the assignment and was a data race.
	safego.Go("runner.stdout", func() {
		defer wg.Done()
		stdoutErr = readLines(stdoutPipe, &stdoutBuf, opts.OnStdoutLine, true)
	})
	safego.Go("runner.stderr", func() {
		defer wg.Done()
		stderrErr = readLines(stderrPipe, &stderrBuf, opts.OnStderrLine, true)
	})

	// Wait in a goroutine so we can observe context cancellation
	done := make(chan error, 1)
	safego.Go("runner.wait", func() {
		wg.Wait()
		done <- cmd.Wait()
	})

	select {
	case <-ctx.Done():
		proc.KillTree(cmd)
		<-done // ensure wait finishes
		return &RunResult{
			Stdout:   stdoutBuf.String(),
			Stderr:   stderrBuf.String(),
			ExitCode: -1,
		}, ctx.Err()

	case err := <-done:
		exitCode := 0
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = -1
			}
		}
		res := &RunResult{
			Stdout:   stdoutBuf.String(),
			Stderr:   stderrBuf.String(),
			ExitCode: exitCode,
		}
		if err != nil {
			return res, fmt.Errorf("runner: command failed with code %d: %w", exitCode, err)
		}
		if scanErr := errors.Join(stdoutErr, stderrErr); scanErr != nil {
			return res, fmt.Errorf("runner: pipe read error: %w", scanErr)
		}
		return res, nil
	}
}

// scanLinesOrCarriageReturn splits on either \n or \r so carriage-return progress lines are yielded.
func scanLinesOrCarriageReturn(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	for i := 0; i < len(data); i++ {
		if data[i] == '\r' || data[i] == '\n' {
			advance = i + 1
			// Consume consecutive \r\n
			if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
				advance = i + 2
			}
			return advance, data[0:i], nil
		}
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// FFmpegProgressParser parses progress from FFmpeg stderr output.
type FFmpegProgressParser struct {
	TotalDuration time.Duration
}

var (
	ffmpegTimeRe  = binaries.FFmpegTimeRe
	ffmpegSpeedRe = binaries.FFmpegSpeedRe
)

// ParseLine implements LineParser for FFmpeg.
func (p *FFmpegProgressParser) ParseLine(line string) (float64, string, bool) {
	matches := binaries.FFmpegTimeRe.FindStringSubmatch(line)
	if len(matches) < 4 {
		return 0, "", false
	}
	h, _ := strconv.Atoi(matches[1])
	m, _ := strconv.Atoi(matches[2])
	s, _ := strconv.ParseFloat(matches[3], 64)

	currentTime := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s*float64(time.Second))
	speed := ""
	if sm := binaries.FFmpegSpeedRe.FindStringSubmatch(line); len(sm) > 1 {
		speed = sm[1]
	}

	pct := 0.0
	if p.TotalDuration > 0 {
		pct = (float64(currentTime) / float64(p.TotalDuration)) * 100
		if pct > 100 {
			pct = 100
		}
	}

	msg := fmt.Sprintf("Time: %02d:%02d:%02.0f", h, m, s)
	if speed != "" {
		msg += fmt.Sprintf(" (speed: %s)", speed)
	}
	return pct, msg, true
}

// YtDlpProgressParser parses progress from yt-dlp stdout output.
type YtDlpProgressParser struct{}

var ytDlpProgressRe = binaries.YtDlpProgressRe

// ParseLine implements LineParser for yt-dlp.
func (p *YtDlpProgressParser) ParseLine(line string) (float64, string, bool) {
	matches := binaries.YtDlpProgressRe.FindStringSubmatch(line)
	if len(matches) < 4 {
		return 0, "", false
	}
	pct, err := strconv.ParseFloat(matches[1], 64)
	if err != nil {
		return 0, "", false
	}
	size := matches[2]
	speed := matches[3]
	msg := fmt.Sprintf("%s / %s at %s", matches[1]+"%", size, speed)
	return pct, msg, true
}

const (
	// ffmpegPipeMicrosecondsPerSec converts FFmpeg `-progress` out_time_us microsecond counters to seconds.
	ffmpegPipeMicrosecondsPerSec = 1_000_000.0
	// ffmpegPipeDefaultUnknownPct reports non-zero activity when total clip duration metadata is unavailable.
	ffmpegPipeDefaultUnknownPct = 10.0
	// ffmpegPipeMinPct and ffmpegPipeMaxPct keep mid-encode progress bounded inside (0, 100) before finalization.
	ffmpegPipeMinPct = 5.0
	ffmpegPipeMaxPct = 98.0
)

// FFmpegPipeProgressParser parses FFmpeg `-progress pipe:1` key=value lines (`out_time_us` / `out_time_ms`).
type FFmpegPipeProgressParser struct {
	TotalDurationUs int64
	MessagePrefix   string
	FallbackPercent float64
	OnTime          func(percent, seconds float64, message string)
}

// ParseLine implements LineParser for FFmpeg `-progress pipe:1` output.
func (p *FFmpegPipeProgressParser) ParseLine(line string) (float64, string, bool) {
	k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
	if !ok || (k != "out_time_us" && k != "out_time_ms") {
		return 0, "", false
	}
	us, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || us < 0 {
		return 0, "", false
	}
	pct := p.FallbackPercent
	if pct <= 0 {
		pct = ffmpegPipeDefaultUnknownPct
	}
	if p.TotalDurationUs > 0 {
		pct = float64(us) / float64(p.TotalDurationUs) * 100.0
		if pct < ffmpegPipeMinPct {
			pct = ffmpegPipeMinPct
		}
		if pct > ffmpegPipeMaxPct {
			pct = ffmpegPipeMaxPct
		}
	}
	sec := float64(us) / ffmpegPipeMicrosecondsPerSec
	prefix := strings.TrimSpace(p.MessagePrefix)
	if prefix == "" {
		prefix = "Processing media"
	}
	msg := fmt.Sprintf("%s (%.1fs)…", prefix, sec)
	if p.OnTime != nil {
		p.OnTime(pct, sec, msg)
		return pct, msg, false
	}
	return pct, msg, true
}

// FFmpegPipeProgressOptions builds RunOptions that stream FFmpeg `-progress pipe:1` updates to progress.Report
// with localized `Key` and `Params{"sec": "<elapsed>"}`.
func FFmpegPipeProgressOptions(ctx context.Context, totalDurationUs int64, key, messagePrefix string) RunOptions {
	return RunOptions{
		ProgressParser: &FFmpegPipeProgressParser{
			TotalDurationUs: totalDurationUs,
			MessagePrefix:   messagePrefix,
			OnTime: func(pct, sec float64, msg string) {
				progress.Report(ctx, progress.Update{
					Percent: pct,
					Message: msg,
					Key:     key,
					Params:  map[string]string{"sec": fmt.Sprintf("%.1f", sec)},
				})
			},
		},
	}
}
