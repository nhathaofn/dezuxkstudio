package editor

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func BenchmarkPCM(b *testing.B) {
	p := filepath.Join(b.TempDir(), "long.raw")
	f, e := os.Create(p)
	if e != nil {
		b.Fatal(e)
	}
	buf := make([]byte, 64000)
	for i := range buf {
		buf[i] = byte(i * 17)
	}
	for range 3600 {
		if _, e := f.Write(buf); e != nil {
			b.Fatal(e)
		}
	}
	if e := f.Close(); e != nil {
		b.Fatal(e)
	}
	b.ResetTimer()
	for range b.N {
		peaks, _, e := readWaveform(context.Background(), p, 4093)
		if e != nil {
			b.Fatal(e)
		}

		b.Logf("%x", sha256.Sum256([]byte(fmt.Sprint(peaks))))
	}
}

func downsampleF32Peaks(raw []byte, maxBuckets int) []float64 {
	totalSamples := len(raw) / 4
	if totalSamples == 0 {
		return []float64{}
	}
	buckets := minIntCache(maxBuckets, totalSamples)
	if buckets < 1 {
		buckets = 1
	}
	peaks := make([]float64, buckets)
	globalMax := 0.0
	for b := 0; b < buckets; b++ {
		s0 := b * totalSamples / buckets
		s1 := (b + 1) * totalSamples / buckets
		if s1 <= s0 {
			s1 = s0 + 1
		}
		var maxAbs float64
		for i := s0; i < s1 && i < totalSamples; i++ {
			bits := binary.LittleEndian.Uint32(raw[i*4 : i*4+4])
			val := float64(math.Float32frombits(bits))
			if math.IsNaN(val) || math.IsInf(val, 0) {
				continue
			}
			av := math.Abs(val)
			if av > maxAbs {
				maxAbs = av
			}
		}
		peaks[b] = maxAbs
		if maxAbs > globalMax {
			globalMax = maxAbs
		}
	}
	if globalMax > 0.0001 {
		scale := 1.0
		if globalMax > 1.0 {
			scale = 1.0 / globalMax
		}
		for i := range peaks {
			v := peaks[i] * scale
			if v > 1.0 {
				v = 1.0
			}
			peaks[i] = math.Round(v*1000) / 1000
		}
	}
	return peaks
}

func TestStreamingPCM(t *testing.T) {
	raw := make([]byte, 175003)
	for i := range raw {
		raw[i] = byte(i*i + 77)
	}
	p := filepath.Join(t.TempDir(), "pcm")
	if e := os.WriteFile(p, raw, 0600); e != nil {
		t.Fatal(e)
	}
	for _, b := range []int{1, 97, 20000} {
		got, _, e := readWaveform(context.Background(), p, b)
		if e != nil || !slices.Equal(got, downsampleF32Peaks(raw, b)) {
			t.Fatal(b, e)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, e := readWaveform(ctx, p, 9); e != context.Canceled {
		t.Fatal(e)
	}
}
