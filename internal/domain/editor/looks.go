package editor

import "math"

// LookPreset describes one built-in creative color grade preset available in /editor.
type LookPreset struct {
	ID          string  `json:"id"`
	Exposure    float64 `json:"exposure"`
	Contrast    float64 `json:"contrast"`
	Temperature float64 `json:"temperature"`
	Tint        float64 `json:"tint"`
	Saturation  float64 `json:"saturation"`
	Highlights  float64 `json:"highlights"`
	Shadows     float64 `json:"shadows"`
}

// LookPresets returns all built-in Look presets matching the WebGL2 compositor and FFmpeg filtergraph.
func LookPresets() []LookPreset {
	return []LookPreset{
		{ID: "none", Exposure: 0, Contrast: 0, Temperature: 0, Tint: 0, Saturation: 0, Highlights: 0, Shadows: 0},
		{ID: "cinematic", Exposure: -0.05, Contrast: 0.22, Temperature: -0.08, Tint: 0.04, Saturation: -0.10, Highlights: -0.12, Shadows: 0.08},
		{ID: "warm", Exposure: 0.08, Contrast: 0.08, Temperature: 0.30, Tint: 0.05, Saturation: 0.14, Highlights: 0.05, Shadows: 0.05},
		{ID: "cool", Exposure: 0, Contrast: 0.12, Temperature: -0.28, Tint: -0.06, Saturation: -0.05, Highlights: 0.08, Shadows: -0.05},
		{ID: "high_contrast", Exposure: 0.05, Contrast: 0.42, Temperature: 0, Tint: 0, Saturation: 0.10, Highlights: 0.18, Shadows: -0.22},
		{ID: "bw", Exposure: 0.04, Contrast: 0.28, Temperature: 0, Tint: 0, Saturation: -1.0, Highlights: 0.10, Shadows: -0.12},
		{ID: "film", Exposure: -0.04, Contrast: 0.14, Temperature: 0.12, Tint: -0.04, Saturation: -0.16, Highlights: -0.15, Shadows: 0.14},
	}
}

// ResolveLookGrade merges the selected LookPreset base with fine-grained ColorGrade slider adjustments.
func ResolveLookGrade(g *ColorGrade) ColorGrade {
	if g == nil {
		return ColorGrade{}
	}
	out := *g
	out.LUTIntensity = cloneFloat64Ptr(g.LUTIntensity)
	if out.LookID != "" && out.LookID != "none" {
		for _, preset := range LookPresets() {
			if preset.ID == out.LookID {
				out.Exposure += preset.Exposure
				out.Contrast += preset.Contrast
				out.Temperature += preset.Temperature
				out.Tint += preset.Tint
				out.Saturation += preset.Saturation
				out.Highlights += preset.Highlights
				out.Shadows += preset.Shadows
				break
			}
		}
	}
	out.Exposure = clampFloat(out.Exposure, -3, 3)
	out.Contrast = clampFloat(out.Contrast, -1, 1)
	out.Temperature = clampFloat(out.Temperature, -1, 1)
	out.Tint = clampFloat(out.Tint, -1, 1)
	out.Saturation = clampFloat(out.Saturation, -1, 2)
	out.Highlights = clampFloat(out.Highlights, -1, 1)
	out.Shadows = clampFloat(out.Shadows, -1, 1)
	if out.LUTIntensity != nil {
		v := clampFloat(*out.LUTIntensity, 0, 1)
		out.LUTIntensity = &v
	} else if out.LUTPath != "" {
		v := 1.0
		out.LUTIntensity = &v
	}
	return out
}

// EvaluateSpeedRamp returns the playback speed multiplier at normalized timeline position timeRatio in [0..1].
func EvaluateSpeedRamp(speed *float64, ramp *SpeedRamp, timeRatio float64) float64 {
	base := 1.0
	if speed != nil && *speed > 0 {
		base = clampFloat(*speed, 0.1, 16.0)
	}
	if ramp == nil || len(ramp.Points) == 0 {
		return base
	}
	if len(ramp.Points) == 1 {
		return clampFloat(ramp.Points[0].Speed, 0.1, 16.0)
	}
	r := clampFloat(timeRatio, 0, 1)
	pts := ramp.Points
	if r <= pts[0].TimeRatio {
		return clampFloat(pts[0].Speed, 0.1, 16.0)
	}
	last := pts[len(pts)-1]
	if r >= last.TimeRatio {
		return clampFloat(last.Speed, 0.1, 16.0)
	}
	for i := 1; i < len(pts); i++ {
		p0, p1 := pts[i-1], pts[i]
		if r <= p1.TimeRatio {
			span := p1.TimeRatio - p0.TimeRatio
			if span <= 1e-6 {
				return clampFloat(p1.Speed, 0.1, 16.0)
			}
			u := (r - p0.TimeRatio) / span
			if ramp.Ease == "smooth" || ramp.Ease == "" {
				u = u * u * (3 - 2*u)
			}
			spd := p0.Speed + (p1.Speed-p0.Speed)*u
			return clampFloat(spd, 0.1, 16.0)
		}
	}
	return base
}

// SpeedRampSourceOffsetMs integrates speed / SpeedRamp across clipTimeMs [0..clip.DurationMs] to map timeline offset -> source offset.
func SpeedRampSourceOffsetMs(cl Clip, clipTimeMs int64) int64 {
	if cl.Freeze || cl.DurationMs <= 0 {
		return cl.SourceStartMs
	}
	t := clipTimeMs
	if t < 0 {
		t = 0
	}
	if t > cl.DurationMs {
		t = cl.DurationMs
	}
	if cl.Reversed {
		t = cl.DurationMs - t
	}
	if cl.SpeedRamp == nil || len(cl.SpeedRamp.Points) == 0 {
		spd := 1.0
		if cl.Speed != nil && *cl.Speed > 0 {
			spd = clampFloat(*cl.Speed, 0.1, 16.0)
		}
		return cl.SourceStartMs + int64(math.Round(float64(t)*spd))
	}
	const steps = 16
	dt := float64(t) / float64(steps)
	var acc float64
	for i := 0; i < steps; i++ {
		mid := (float64(i) + 0.5) / float64(steps)
		ratio := (mid * float64(t)) / float64(cl.DurationMs)
		acc += EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, ratio) * dt
	}
	return cl.SourceStartMs + int64(math.Round(acc))
}

func clampFloat(v, minVal, maxVal float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return minVal
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}
