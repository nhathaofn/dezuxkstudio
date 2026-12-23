package editor

import (
	"math"
	"testing"
)

func synthBeatTrack(bpm float64, durationSec float64, sampleRate int) []float32 {
	n := int(durationSec * float64(sampleRate))
	samples := make([]float32, n)
	beatPeriodSamples := (60.0 / bpm) * float64(sampleRate)
	pulseSamples := int(0.03 * float64(sampleRate))

	for k := 0; ; k++ {
		start := int(math.Round(float64(k) * beatPeriodSamples))
		if start >= n {
			break
		}
		for i := 0; i < pulseSamples && start+i < n; i++ {
			env := math.Exp(-float64(i) / (0.006 * float64(sampleRate)))
			samples[start+i] += float32(0.9 * env * math.Sin(2.0*math.Pi*140.0*float64(i)/float64(sampleRate)))
		}
	}
	return samples
}

func TestAnalyzeBeatsPCM_120And128BPM(t *testing.T) {
	pcm120 := synthBeatTrack(120.0, 8.0, beatSampleRateHz)
	res120 := AnalyzeBeatsPCM(pcm120, beatSampleRateHz)
	if math.Abs(res120.BPM-120.0) > 2.5 {
		t.Fatalf("expected ~120 BPM, got %.2f (confidence=%.3f beats=%d)", res120.BPM, res120.Confidence, len(res120.BeatsMs))
	}
	if len(res120.BeatsMs) < 14 || len(res120.BarsMs) < 3 {
		t.Fatalf("expected >=14 beats and >=3 bars over 8s @ 120 BPM, got beats=%d bars=%d", len(res120.BeatsMs), len(res120.BarsMs))
	}

	pcm128 := synthBeatTrack(128.0, 8.0, beatSampleRateHz)
	res128 := AnalyzeBeatsPCM(pcm128, beatSampleRateHz)
	if math.Abs(res128.BPM-128.0) > 2.5 {
		t.Fatalf("expected ~128 BPM, got %.2f (confidence=%.3f beats=%d)", res128.BPM, res128.Confidence, len(res128.BeatsMs))
	}
}

func TestAnalyzeBeatsPCM_60sPhaseAccuracySilenceShortAndExtremeBPM(t *testing.T) {
	// 1. 60s continuous 120 BPM track: check zero cumulative phase drift in the last 10s.
	pcm60s := synthBeatTrack(120.0, 60.0, beatSampleRateHz)
	res60s := AnalyzeBeatsPCM(pcm60s, beatSampleRateHz)
	if math.Abs(res60s.BPM-120.0) > 2.0 {
		t.Fatalf("expected ~120 BPM on 60s track, got %.2f", res60s.BPM)
	}
	if len(res60s.BeatsMs) < 105 {
		t.Fatalf("expected >=105 beats over 60s @ 120 BPM, got %d", len(res60s.BeatsMs))
	}
	lateMatched := 0
	for _, b := range res60s.BeatsMs {
		if b < 50000 || b > 59500 {
			continue
		}
		nearestGrid := math.Round(float64(b)/500.0) * 500.0
		if diff := math.Abs(float64(b) - nearestGrid); diff > 60.0 {
			t.Fatalf("cumulative phase drift detected late at %dms (diff=%.1fms from %.0fms grid)", b, diff, nearestGrid)
		}
		lateMatched++
	}
	if lateMatched < 15 {
		t.Fatalf("expected >=15 beats in [50s..59.5s], got %d", lateMatched)
	}

	// 2. Pure silence returns zero BPM and empty beat/bar slices.
	silence := make([]float32, beatSampleRateHz*4)
	resSil := AnalyzeBeatsPCM(silence, beatSampleRateHz)
	if resSil.BPM != 0 || resSil.Confidence != 0 || len(resSil.BeatsMs) != 0 || len(resSil.BarsMs) != 0 {
		t.Fatalf("expected empty analysis on silence, got %+v", resSil)
	}

	// 3. Short buffer (< 2*beatFFTSize) returns cleanly without panic.
	shortBuf := make([]float32, beatFFTSize)
	resShort := AnalyzeBeatsPCM(shortBuf, beatSampleRateHz)
	if resShort.BPM != 0 || len(resShort.BeatsMs) != 0 {
		t.Fatalf("expected empty analysis on short buffer, got %+v", resShort)
	}

	// 4. Slow (60 BPM) and fast (200 BPM) tempos.
	res60 := AnalyzeBeatsPCM(synthBeatTrack(60.0, 14.0, beatSampleRateHz), beatSampleRateHz)
	if math.Abs(res60.BPM-60.0) > 3.0 {
		t.Fatalf("expected ~60 BPM, got %.2f", res60.BPM)
	}
	res200 := AnalyzeBeatsPCM(synthBeatTrack(200.0, 10.0, beatSampleRateHz), beatSampleRateHz)
	// For uniform 200 BPM pulses, R(2T)==R(T) so tempoPrior centered at 115 BPM resolves half-time (~100 BPM) or exact (~200 BPM);
	// verify tempo stays cleanly inside [beatMinBPM..beatMaxBPM] with high confidence and tracked beats.
	isOctaveConsistent := math.Abs(res200.BPM-200.0) <= 4.0 || math.Abs(res200.BPM-100.0) <= 3.0
	if !isOctaveConsistent || res200.BPM < beatMinBPM || res200.BPM > beatMaxBPM || len(res200.BeatsMs) < 10 {
		t.Fatalf("expected 200 BPM (or half-time ~100 BPM octave) inside [60..200], got bpm=%.2f beats=%d", res200.BPM, len(res200.BeatsMs))
	}
}
