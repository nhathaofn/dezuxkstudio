package editor

// sliceEffects maps a retained timeline interval back to its original animation.
func sliceEffects(dst *Clip, src Clip, head, duration int64) {
	if duration <= 0 || src.DurationMs <= 0 || head == 0 && duration == src.DurationMs {
		return
	}
	dst.FadeInMs = min(duration, max(0, src.FadeInMs-max(0, head)))
	dst.FadeOutMs = min(duration, max(0, src.FadeOutMs-max(0, src.DurationMs-head-duration)))
	a, b := float64(head)/float64(src.DurationMs), float64(head+duration)/float64(src.DurationMs)
	if src.SpeedRamp != nil && len(src.SpeedRamp.Points) > 0 {
		r := *src.SpeedRamp
		r.Points = nil
		add := func(x float64) {
			r.Points = append(r.Points, SpeedRampPoint{TimeRatio: (x - a) / (b - a), Speed: EvaluateSpeedRamp(src.Speed, src.SpeedRamp, x)})
		}
		add(a)
		for _, pt := range src.SpeedRamp.Points {
			if pt.TimeRatio > a && pt.TimeRatio < b {
				add(pt.TimeRatio)
			}
		}
		add(b)
		dst.SpeedRamp = &r
	}
	if src.Transform != nil && src.Transform.ZoomMove != nil && src.Transform.ZoomMove.Enabled {
		tr := *src.Transform
		z := *tr.ZoomMove
		if z.StartScale <= 0 {
			z.StartScale = 1
		}
		if z.EndScale <= 0 {
			z.EndScale = z.StartScale
		}
		lerp := func(x, y float64) (float64, float64) {
			return x + (y-x)*clampFloat(a, 0, 1), x + (y-x)*clampFloat(b, 0, 1)
		}
		z.StartScale, z.EndScale = lerp(z.StartScale, z.EndScale)
		z.StartX, z.EndX = lerp(z.StartX, z.EndX)
		z.StartY, z.EndY = lerp(z.StartY, z.EndY)
		tr.ZoomMove = &z
		dst.Transform = &tr
	}
}
