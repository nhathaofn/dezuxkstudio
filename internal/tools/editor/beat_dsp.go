package editor

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"app/internal/apperr"
	"app/internal/config"
	domaineditor "app/internal/domain/editor"
	"app/internal/proc"
	"app/internal/resources"
	"app/internal/safego"
)

const (
	beatSampleRateHz = 22050
	beatFFTSize      = 1024
	beatHopSize      = 512
	beatMinBPM       = 60.0
	beatMaxBPM       = 200.0
)

// AnalyzeBeatsPCM runs pure-Go FFT spectral-flux onset detection and autocorrelation BPM tracking on mono float32 PCM.
func AnalyzeBeatsPCM(samples []float32, sampleRate int) domaineditor.MediaBeatsAnalysis {
	if sampleRate <= 0 {
		sampleRate = beatSampleRateHz
	}
	durationMs := int64(math.Round(float64(len(samples)) / float64(sampleRate) * 1000.0))
	if len(samples) < beatFFTSize*2 {
		return domaineditor.MediaBeatsAnalysis{
			BPM:        0,
			Confidence: 0,
			DurationMs: durationMs,
			BeatsMs:    []int64{},
			BarsMs:     []int64{},
		}
	}

	numFrames := 1 + (len(samples)-beatFFTSize)/beatHopSize
	if numFrames < 8 {
		return domaineditor.MediaBeatsAnalysis{DurationMs: durationMs, BeatsMs: []int64{}, BarsMs: []int64{}}
	}

	window := make([]float64, beatFFTSize)
	for i := 0; i < beatFFTSize; i++ {
		window[i] = 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)/float64(beatFFTSize-1)))
	}

	halfBins := beatFFTSize / 2
	prevMag := make([]float64, halfBins)
	re := make([]float64, beatFFTSize)
	im := make([]float64, beatFFTSize)
	flux := make([]float64, numFrames)

	for f := 0; f < numFrames; f++ {
		off := f * beatHopSize
		for i := 0; i < beatFFTSize; i++ {
			re[i] = float64(samples[off+i]) * window[i]
			im[i] = 0
		}
		fftRadix2(re, im)

		var posFlux float64
		for b := 1; b < halfBins; b++ {
			mag := math.Hypot(re[b], im[b])
			if f > 0 {
				diff := mag - prevMag[b]
				if diff > 0 {
					posFlux += diff
				}
			}
			prevMag[b] = mag
		}
		flux[f] = posFlux
	}

	// Normalize spectral flux by subtracting local moving average & thresholding.
	hopSec := float64(beatHopSize) / float64(sampleRate)
	winRadius := maxInt(3, int(math.Round(0.25/hopSec)))
	onset := make([]float64, numFrames)
	var sumOnset float64
	for i := 0; i < numFrames; i++ {
		lo := maxInt(0, i-winRadius)
		hi := minInt(numFrames-1, i+winRadius)
		var mean float64
		for k := lo; k <= hi; k++ {
			mean += flux[k]
		}
		mean /= float64(hi - lo + 1)
		v := flux[i] - mean
		if v > 0 {
			onset[i] = v
			sumOnset += v
		}
	}
	if sumOnset <= 1e-9 {
		return domaineditor.MediaBeatsAnalysis{DurationMs: durationMs, BeatsMs: []int64{}, BarsMs: []int64{}}
	}

	// Estimate dominant beat period via normalized autocorrelation over [beatMinBPM..beatMaxBPM].
	minLag := maxInt(2, int(math.Round((60.0/beatMaxBPM)/hopSec)))
	maxLag := minInt(numFrames/2, int(math.Round((60.0/beatMinBPM)/hopSec)))
	if maxLag <= minLag {
		return domaineditor.MediaBeatsAnalysis{DurationMs: durationMs, BeatsMs: []int64{}, BarsMs: []int64{}}
	}

	var selfZero float64
	for _, v := range onset {
		selfZero += v * v
	}

	normAC := func(lag int) float64 {
		overlap := numFrames - lag
		if overlap <= 0 {
			return 0
		}
		var ac float64
		for i := 0; i < overlap; i++ {
			ac += onset[i] * onset[i+lag]
		}
		return ac / float64(overlap)
	}

	bestScore := -1.0
	bestLag := minLag
	for lag := minLag; lag <= maxLag; lag++ {
		ac := normAC(lag)
		// Gently prefer common musical tempi around ~115 BPM to avoid double/half-time octave ambiguity.
		bpm := 60.0 / (float64(lag) * hopSec)
		tempoPrior := math.Exp(-0.5 * math.Pow(math.Log2(bpm/115.0)/0.65, 2))
		score := ac * tempoPrior
		if score > bestScore {
			bestScore = score
			bestLag = lag
		}
	}

	// Refine lag via parabolic interpolation around bestLag.
	refinedLag := float64(bestLag)
	if bestLag > minLag && bestLag < maxLag {
		y0, y1, y2 := normAC(bestLag-1), normAC(bestLag), normAC(bestLag+1)
		denom := 2.0 * (y0 - 2.0*y1 + y2)
		if math.Abs(denom) > 1e-9 {
			delta := clampF((y0-y2)/denom, -0.5, 0.5)
			refinedLag += delta
		}
	}

	bpm := math.Round((60.0/(refinedLag*hopSec))*10.0) / 10.0
	confidence := 0.0
	if selfZero > 1e-9 {
		selfZeroMean := selfZero / float64(numFrames)
		confidence = math.Round(clampF(normAC(bestLag)/selfZeroMean, 0, 1)*1000) / 1000
	}

	// Find optimal initial beat phase inside [0 .. refinedLag) by summing onset energy across the fractional beat grid.
	bestPhase := 0
	bestPhaseSum := -1.0
	phaseLimit := maxInt(1, int(math.Ceil(refinedLag)))
	for phase := 0; phase < phaseLimit; phase++ {
		var s float64
		for p := float64(phase); ; p += refinedLag {
			idx := int(math.Round(p))
			if idx >= numFrames {
				break
			}
			s += onset[idx]
		}
		if s > bestPhaseSum {
			bestPhaseSum = s
			bestPhase = phase
		}
	}

	// Snap each grid position to the strongest local onset within ±12% of a beat interval.
	snapTol := maxInt(1, int(math.Round(refinedLag*0.12)))
	var beatsMs []int64
	seenMs := map[int64]bool{}
	pos := float64(bestPhase)
	for int(math.Round(pos)) < numFrames {
		center := int(math.Round(pos))
		lo := maxInt(0, center-snapTol)
		hi := minInt(numFrames-1, center+snapTol)
		peakIdx := center
		peakVal := -1.0
		for k := lo; k <= hi; k++ {
			if onset[k] > peakVal {
				peakVal = onset[k]
				peakIdx = k
			}
		}
		// Anchor beat timestamps to onset frame start for crisp visual cuts.
		edgeMs := int64(math.Round(float64(peakIdx) * hopSec * 1000.0))
		if edgeMs < 0 {
			edgeMs = 0
		}
		if edgeMs <= durationMs && !seenMs[edgeMs] {
			seenMs[edgeMs] = true
			beatsMs = append(beatsMs, edgeMs)
		}
		pos += refinedLag
	}
	sort.Slice(beatsMs, func(i, j int) bool { return beatsMs[i] < beatsMs[j] })

	var barsMs []int64
	for i := 0; i < len(beatsMs); i += 4 {
		barsMs = append(barsMs, beatsMs[i])
	}

	return domaineditor.MediaBeatsAnalysis{
		BPM:        bpm,
		Confidence: confidence,
		DurationMs: durationMs,
		BeatsMs:    beatsMs,
		BarsMs:     barsMs,
	}
}

// DetectBeatsFFmpeg decodes audio to mono 22.05kHz PCM in memory and extracts beats in pure Go DSP.
func DetectBeatsFFmpeg(ctx context.Context, ffmpegPath, mediaPath string) (domaineditor.MediaBeatsAnalysis, error) {
	return detectBeatsFFmpeg(ctx, ffmpegPath, mediaPath, config.ResolveEditorConfig(config.EditorConfig{}).WaveformTimeout)
}

func detectBeatsFFmpeg(ctx context.Context, ffmpegPath, mediaPath string, timeout time.Duration) (domaineditor.MediaBeatsAnalysis, error) {
	if strings.TrimSpace(ffmpegPath) == "" {
		return domaineditor.MediaBeatsAnalysis{}, apperr.Unavailable("ffmpeg binary is not installed").WithMsg("errors.studio.ffmpeg_missing", nil)
	}
	if timeout <= 0 {
		timeout = config.ResolveEditorConfig(config.EditorConfig{}).WaveformTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	release, err := resources.App.Acquire(runCtx, resources.Cost{CPU: 2, MiB: 512})
	if err != nil {
		return domaineditor.MediaBeatsAnalysis{}, err
	}
	defer release()
	// Cap PCM analysis decode to 15 minutes so pathological inputs never exhaust memory.
	cmd := proc.Command(context.Background(), ffmpegPath,
		"-v", "error",
		"-t", "900",
		"-i", mediaPath,
		"-vn",
		"-ac", "1",
		"-ar", fmt.Sprintf("%d", beatSampleRateHz),
		"-f", "f32le",
		"pipe:1",
	)
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := proc.Start(cmd); err != nil {
		return domaineditor.MediaBeatsAnalysis{}, apperr.Wrap(apperr.CodeInternal, "ffmpeg pcm decode for beat detection failed", err)
	}
	defer proc.Release(cmd)

	done := make(chan error, 1)
	safego.Go("beat_dsp.wait", func() {
		done <- cmd.Wait()
	})

	select {
	case <-runCtx.Done():
		proc.KillTree(cmd)
		<-done
		return domaineditor.MediaBeatsAnalysis{}, apperr.Wrap(apperr.From(runCtx.Err()).Code, "ffmpeg pcm decode for beat detection cancelled or timed out", runCtx.Err())
	case err := <-done:
		if err != nil {
			cause := err
			if msg := lastLines(stderr.String(), 6); msg != "" {
				cause = fmt.Errorf("%w: %s", err, msg)
			}
			return domaineditor.MediaBeatsAnalysis{}, apperr.Wrap(apperr.CodeInternal, "ffmpeg pcm decode for beat detection failed", cause)
		}
	}
	raw := stdout.Bytes()
	nSamples := len(raw) / 4
	samples := make([]float32, nSamples)
	for i := 0; i < nSamples; i++ {
		bits := binary.LittleEndian.Uint32(raw[i*4 : i*4+4])
		val := math.Float32frombits(bits)
		if math.IsNaN(float64(val)) || math.IsInf(float64(val), 0) {
			val = 0
		}
		samples[i] = val
	}
	return AnalyzeBeatsPCM(samples, beatSampleRateHz), nil
}

// fftRadix2 performs an in-place iterative Cooley-Tukey radix-2 FFT where len(re) == len(im) is a power of 2.
func fftRadix2(re, im []float64) {
	n := len(re)
	if n <= 1 {
		return
	}
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		angleStep := -2.0 * math.Pi / float64(size)
		wStepRe := math.Cos(angleStep)
		wStepIm := math.Sin(angleStep)
		for i := 0; i < n; i += size {
			wRe, wIm := 1.0, 0.0
			for j := 0; j < half; j++ {
				uRe, uIm := re[i+j], im[i+j]
				vRe := re[i+j+half]*wRe - im[i+j+half]*wIm
				vIm := re[i+j+half]*wIm + im[i+j+half]*wRe
				re[i+j] = uRe + vRe
				im[i+j] = uIm + vIm
				re[i+j+half] = uRe - vRe
				im[i+j+half] = uIm - vIm
				nextRe := wRe*wStepRe - wIm*wStepIm
				wIm = wRe*wStepIm + wIm*wStepRe
				wRe = nextRe
			}
		}
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
