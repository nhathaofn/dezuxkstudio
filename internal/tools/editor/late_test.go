package editor

import (
	"app/internal/config"
	d "app/internal/domain/editor"
	"crypto/sha256"
	"os/exec"
	"path/filepath"
	"testing"
)

func BenchmarkLateCuts(b *testing.B) {
	path := filepath.Join(b.TempDir(), "long.mp4")
	if out, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=160x90:r=25:d=300", "-f", "lavfi", "-i", "sine=f=441:r=48000:d=300", "-c:v", "libx264", "-preset", "ultrafast", "-g", "50", "-c:a", "aac", path).CombinedOutput(); e != nil {
		b.Fatal(e, string(out))
	}
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for i := 0; i < 10; i++ {
			cl := d.Clip{Kind: d.ClipVideo, MediaPath: path, DurationMs: 800, SourceStartMs: int64(276137 + i*2071)}
			p := buildWindowPlan(timedWindow{EndMs: 800, Tracks: []d.Track{{Kind: d.TrackVideo, Clips: []d.Clip{cl}}, {Kind: d.TrackAudio, Clips: []d.Clip{cl}}}}, exportSettings{Width: 160, Height: 90, FPS: 25}, "", config.StudioConfig{})
			args := append([]string{"-v", "error"}, p.InputArgs...)
			out, e := exec.Command("ffmpeg", append(args, "-filter_complex", p.FilterScript, "-map", "[vout]", "-map", "[aout]", "-t", "0.8", "-f", "framemd5", "-")...).CombinedOutput()
			if e != nil {
				b.Fatal(e, string(out), p.FilterScript)
			}
			b.Logf("%d %x", i, sha256.Sum256(out))
		}
	}
}
