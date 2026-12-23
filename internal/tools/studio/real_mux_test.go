package studio

import (
	"app/internal/config"
	"app/internal/contracts"
	"math"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRealDubMapping(t *testing.T) {
	dir := t.TempDir()
	run := func(t *testing.T, args ...string) {
		t.Helper()
		if b, e := exec.Command("ffmpeg", append([]string{"-v", "error"}, args...)...).CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, b)
		}
	}
	off := false
	for _, audio := range []bool{false, true} {
		vid := filepath.Join(dir, strconv.FormatBool(audio)+".mp4")
		args := []string{"-f", "lavfi", "-i", "testsrc2=s=160x120"}
		if audio {
			args = append(args, "-f", "lavfi", "-i", "sine=f=220")
		}
		run(t, append(args, "-t", "1", vid)...)
		for _, d := range []string{"0.6", "1.4"} {
			dub := filepath.Join(dir, d+".wav")
			run(t, "-y", "-f", "lavfi", "-i", "sine=f=880", "-t", d, dub)
			dur, _ := strconv.ParseFloat(d, 64)
			for _, mode := range []string{"freeze_last_frame", "trim", "speed_up"} {
				t.Run(strconv.FormatBool(audio)+"/"+d+"/"+mode, func(t *testing.T) {
					out := filepath.Join(t.TempDir(), "out.mp4")
					a, _, _ := buildDubMuxArgs(contracts.TTSDubMuxInput{OverflowMode: mode, DuckOriginal: &off}, config.StudioConfig{}, vid, dub, out, contracts.ProbeMediaOutput{DurationSec: 1, HasAudio: audio}, contracts.ProbeMediaOutput{DurationSec: dur})
					run(t, a...)
					b, e := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type:format=duration", "-of", "csv=p=0", out).CombinedOutput()
					f := strings.Fields(string(b))
					if e != nil || len(f) != 3 || f[0] != "video" || f[1] != "audio" {
						t.Fatalf("%v %s", e, b)
					}
					got, e := strconv.ParseFloat(f[2], 64)
					want := 1.0
					if mode == "freeze_last_frame" && dur > 1 {
						want = dur
					}
					if e != nil || math.Abs(got-want) > .08 {
						t.Fatalf("duration %v want %v", got, want)
					}
				})
			}
		}
	}
}
