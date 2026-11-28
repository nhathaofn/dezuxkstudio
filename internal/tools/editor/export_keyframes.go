package editor

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	domaineditor "app/internal/domain/editor"
)

func findKeyframeTrack(tracks []domaineditor.KeyframeTrack, prop domaineditor.KeyframeProperty) (domaineditor.KeyframeTrack, bool) {
	for _, tr := range tracks {
		if tr.Property == prop && len(tr.Points) > 0 {
			return tr, true
		}
	}
	return domaineditor.KeyframeTrack{}, false
}

func hasAnyTransformKeyframe(tracks []domaineditor.KeyframeTrack) bool {
	for _, prop := range []domaineditor.KeyframeProperty{
		domaineditor.KeyframeScale,
		domaineditor.KeyframePosX,
		domaineditor.KeyframePosY,
		domaineditor.KeyframeRotation,
	} {
		if _, ok := findKeyframeTrack(tracks, prop); ok {
			return true
		}
	}
	return false
}

func hasTextKeyframes(cl domaineditor.Clip) bool {
	for _, prop := range []domaineditor.KeyframeProperty{
		domaineditor.KeyframePosX,
		domaineditor.KeyframePosY,
		domaineditor.KeyframeOpacity,
	} {
		if _, ok := findKeyframeTrack(cl.Keyframes, prop); ok {
			return true
		}
	}
	return false
}

func sortedKeyframePoints(pts []domaineditor.KeyframePoint) []domaineditor.KeyframePoint {
	if len(pts) == 0 {
		return nil
	}
	filtered := make([]domaineditor.KeyframePoint, 0, len(pts))
	for _, pt := range pts {
		if math.IsNaN(pt.Value) || math.IsInf(pt.Value, 0) {
			continue
		}
		filtered = append(filtered, pt)
	}
	if len(filtered) <= 1 {
		return filtered
	}
	slices.SortStableFunc(filtered, func(a, b domaineditor.KeyframePoint) int {
		return cmp.Compare(a.TimeMs, b.TimeMs)
	})
	out := make([]domaineditor.KeyframePoint, 0, len(filtered))
	for _, pt := range filtered {
		if len(out) > 0 && out[len(out)-1].TimeMs == pt.TimeMs {
			out[len(out)-1] = pt
			continue
		}
		out = append(out, pt)
	}
	return out
}

func buildKeyframeExpr(track domaineditor.KeyframeTrack, fallback float64) string {
	return buildKeyframeExprWithTimeVar(track, fallback, "t")
}

// buildKeyframeExprWithTimeVar builds a single-quote-free FFmpeg expression evaluating track
// over clip-local seconds using timeVar ("t" for most filters, "T" for geq).
func buildKeyframeExprWithTimeVar(track domaineditor.KeyframeTrack, fallback float64, timeVar string) string {
	if strings.TrimSpace(timeVar) == "" {
		timeVar = "t"
	}
	if math.IsNaN(fallback) || math.IsInf(fallback, 0) {
		fallback = 0
	}
	pts := sortedKeyframePoints(track.Points)
	if len(pts) == 0 {
		return fmt.Sprintf("%.6f", fallback)
	}
	if len(pts) == 1 {
		return fmt.Sprintf("%.6f", pts[0].Value)
	}

	segExprs := make([]string, len(pts)-1)
	for i := 0; i < len(pts)-1; i++ {
		p0 := pts[i]
		p1 := pts[i+1]
		t0 := float64(p0.TimeMs) / 1000.0
		t1 := float64(p1.TimeMs) / 1000.0
		dt := t1 - t0
		dv := p1.Value - p0.Value
		if dt <= 1e-6 {
			segExprs[i] = fmt.Sprintf("%.6f", p1.Value)
			continue
		}
		if p0.Easing == domaineditor.EaseHold || math.Abs(dv) < 1e-9 {
			segExprs[i] = fmt.Sprintf("%.6f", p0.Value)
			continue
		}
		t0Expr := fmt.Sprintf("%.4f", t0)
		if t0 < 0 {
			t0Expr = fmt.Sprintf("(%.4f)", t0)
		}
		u := fmt.Sprintf("((%s-%s)/%.4f)", timeVar, t0Expr, dt)
		switch p0.Easing {
		case domaineditor.EaseIn:
			segExprs[i] = fmt.Sprintf("(%.6f+(%.6f)*pow(%s,2))", p0.Value, dv, u)
		case domaineditor.EaseOut:
			segExprs[i] = fmt.Sprintf("(%.6f+(%.6f)*(1-pow(1-%s,2)))", p0.Value, dv, u)
		case domaineditor.EaseInOut:
			segExprs[i] = fmt.Sprintf("(%.6f+(%.6f)*(pow(%s,2)*(3-2*%s)))", p0.Value, dv, u, u)
		default: // EaseLinear or ""
			segExprs[i] = fmt.Sprintf("(%.6f+(%.6f)*%s)", p0.Value, dv, u)
		}
	}

	expr := fmt.Sprintf("%.6f", pts[len(pts)-1].Value)
	for i := len(pts) - 2; i >= 0; i-- {
		t1 := float64(pts[i+1].TimeMs) / 1000.0
		expr = fmt.Sprintf("if(lt(%s,%.4f),%s,%s)", timeVar, t1, segExprs[i], expr)
	}
	t0 := float64(pts[0].TimeMs) / 1000.0
	return fmt.Sprintf("if(lte(%s,%.4f),%.6f,%s)", timeVar, t0, pts[0].Value, expr)
}

func evalSortedPointsAt(pts []domaineditor.KeyframePoint, tMs int64, fallback float64) float64 {
	if len(pts) == 0 {
		return fallback
	}
	if tMs <= pts[0].TimeMs {
		return pts[0].Value
	}
	last := pts[len(pts)-1]
	if tMs >= last.TimeMs {
		return last.Value
	}
	for i := 1; i < len(pts); i++ {
		p1 := pts[i]
		if tMs == p1.TimeMs {
			return p1.Value
		}
		if tMs < p1.TimeMs {
			return evalSegmentRatio(pts[i-1], p1, tMs)
		}
	}
	return last.Value
}

func evalSegmentRatio(p0, p1 domaineditor.KeyframePoint, tMs int64) float64 {
	span := p1.TimeMs - p0.TimeMs
	if span <= 0 {
		return p1.Value
	}
	if p0.Easing == domaineditor.EaseHold {
		return p0.Value
	}
	u := clampF(float64(tMs-p0.TimeMs)/float64(span), 0, 1)
	var factor float64
	switch p0.Easing {
	case domaineditor.EaseIn:
		factor = u * u
	case domaineditor.EaseOut:
		inv := 1.0 - u
		factor = 1.0 - inv*inv
	case domaineditor.EaseInOut:
		factor = u * u * (3.0 - 2.0*u)
	default:
		factor = u
	}
	return p0.Value + (p1.Value-p0.Value)*factor
}

// evalTrackInterval returns start and end values across [t0Ms, t1Ms] inside one keyframe segment
// so EaseHold holds p0.Value right up to p1.TimeMs and steps cleanly on the next interval.
func evalTrackInterval(pts []domaineditor.KeyframePoint, t0Ms, t1Ms int64, fallback float64) (float64, float64) {
	if len(pts) == 0 {
		return fallback, fallback
	}
	v0 := evalSortedPointsAt(pts, t0Ms, fallback)
	if t1Ms <= pts[0].TimeMs {
		return v0, pts[0].Value
	}
	last := pts[len(pts)-1]
	if t0Ms >= last.TimeMs {
		return v0, last.Value
	}
	for i := 1; i < len(pts); i++ {
		p0 := pts[i-1]
		p1 := pts[i]
		if t0Ms >= p0.TimeMs && t1Ms <= p1.TimeMs {
			if p0.Easing == domaineditor.EaseHold {
				return p0.Value, p0.Value
			}
			return v0, evalSegmentRatio(p0, p1, t1Ms)
		}
	}
	return v0, evalSortedPointsAt(pts, t1Ms, fallback)
}

func needsDenseTextSteps(pts []domaineditor.KeyframePoint) bool {
	if len(pts) > 2 {
		return true
	}
	for i := 0; i < len(pts)-1; i++ {
		switch pts[i].Easing {
		case "", domaineditor.EaseLinear, domaineditor.EaseHold:
		default:
			return true
		}
	}
	return false
}

func evalClipFadeMultiplier(cl domaineditor.Clip, tMs int64) float64 {
	if cl.DurationMs <= 0 {
		return 1.0
	}
	mul := 1.0
	if cl.FadeInMs > 0 {
		fIn := minInt64(cl.FadeInMs, cl.DurationMs)
		if tMs < fIn {
			mul *= clampF(float64(tMs)/float64(maxInt64(1, fIn)), 0, 1)
		}
	}
	if cl.FadeOutMs > 0 {
		fOut := minInt64(cl.FadeOutMs, cl.DurationMs)
		fadeStart := cl.DurationMs - fOut
		if tMs > fadeStart {
			mul *= clampF(float64(cl.DurationMs-tMs)/float64(maxInt64(1, fOut)), 0, 1)
		}
	}
	return mul
}

func assAlphaByte(opacity float64) int {
	return int(math.Round((1.0 - clampF(opacity, 0, 1)) * 255.0))
}

func buildTextKeyframeDialogues(cl domaineditor.Clip, styleName string, playResX, playResY int) []struct{ Start, End, Text string } {
	_ = styleName
	st := cl.TextStyle
	if st == nil || cl.DurationMs <= 0 {
		return nil
	}
	durMs := cl.DurationMs

	pxStatic := float64(playResX) * 0.5
	pyStatic := float64(playResY) * 0.85
	normFallbackX := 0.5
	normFallbackY := 0.85
	if st.PosX != nil {
		if *st.PosX <= 1.0 {
			normFallbackX = clampF(*st.PosX, 0, 1)
			pxStatic = normFallbackX * float64(playResX)
		} else {
			pxStatic = *st.PosX
			normFallbackX = pxStatic / float64(maxInt(1, playResX))
		}
	}
	if st.PosY != nil {
		if *st.PosY <= 1.0 {
			normFallbackY = clampF(*st.PosY, 0, 1)
			pyStatic = normFallbackY * float64(playResY)
		} else {
			pyStatic = *st.PosY
			normFallbackY = pyStatic / float64(maxInt(1, playResY))
		}
	}

	fallbackOpacity := 1.0
	if cl.Opacity != nil {
		fallbackOpacity = clampF(*cl.Opacity, 0, 1)
	}

	posXTr, hasPosX := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframePosX)
	posYTr, hasPosY := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframePosY)
	opTr, hasOp := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframeOpacity)

	ptsX := sortedKeyframePoints(posXTr.Points)
	ptsY := sortedKeyframePoints(posYTr.Points)
	ptsOp := sortedKeyframePoints(opTr.Points)
	if len(ptsX) == 0 {
		hasPosX = false
	}
	if len(ptsY) == 0 {
		hasPosY = false
	}
	if len(ptsOp) == 0 {
		hasOp = false
	}

	dense := needsDenseTextSteps(ptsX) || needsDenseTextSteps(ptsY) || needsDenseTextSteps(ptsOp)
	bpSet := map[int64]bool{0: true, durMs: true}
	for _, pts := range [][]domaineditor.KeyframePoint{ptsX, ptsY, ptsOp} {
		for _, pt := range pts {
			if pt.TimeMs > 0 && pt.TimeMs < durMs {
				bpSet[pt.TimeMs] = true
			}
		}
	}
	if hasOp && cl.FadeInMs > 0 && cl.FadeInMs < durMs {
		bpSet[cl.FadeInMs] = true
	}
	if hasOp && cl.FadeOutMs > 0 && durMs-cl.FadeOutMs > 0 {
		bpSet[durMs-cl.FadeOutMs] = true
	}
	if dense {
		const stepMs = int64(100)
		for t := stepMs; t < durMs; t += stepMs {
			bpSet[t] = true
		}
	}

	rawBPs := make([]int64, 0, len(bpSet))
	for t := range bpSet {
		rawBPs = append(rawBPs, t)
	}
	slices.Sort(rawBPs)

	// Collapse sub-centisecond gaps so every ASS Dialogue has Start < End in H:MM:SS.cc format.
	bps := make([]int64, 0, len(rawBPs))
	bps = append(bps, 0)
	for i := 1; i < len(rawBPs)-1; i++ {
		if formatASSTime(cl.StartMs+rawBPs[i]) != formatASSTime(cl.StartMs+bps[len(bps)-1]) {
			bps = append(bps, rawBPs[i])
		}
	}
	if formatASSTime(cl.StartMs+durMs) != formatASSTime(cl.StartMs+bps[len(bps)-1]) {
		bps = append(bps, durMs)
	} else if len(bps) > 1 {
		bps[len(bps)-1] = durMs
	} else {
		bps = append(bps, durMs)
	}

	singleInterval := len(bps) == 2
	useInlineFad := singleInterval && !hasOp && (cl.FadeInMs > 0 || cl.FadeOutMs > 0)

	escText := escapeASSText(st.Text)
	out := make([]struct{ Start, End, Text string }, 0, len(bps)-1)
	for i := 0; i < len(bps)-1; i++ {
		t0 := bps[i]
		t1 := bps[i+1]
		sStr := formatASSTime(cl.StartMs + t0)
		eStr := formatASSTime(cl.StartMs + t1)
		if sStr == eStr {
			continue
		}

		var tags strings.Builder
		if hasPosX || hasPosY {
			nx0, nx1 := evalTrackInterval(ptsX, t0, t1, normFallbackX)
			ny0, ny1 := evalTrackInterval(ptsY, t0, t1, normFallbackY)
			if !hasPosX {
				nx0, nx1 = normFallbackX, normFallbackX
			}
			if !hasPosY {
				ny0, ny1 = normFallbackY, normFallbackY
			}
			rx0 := int(math.Round(nx0 * float64(playResX)))
			ry0 := int(math.Round(ny0 * float64(playResY)))
			rx1 := int(math.Round(nx1 * float64(playResX)))
			ry1 := int(math.Round(ny1 * float64(playResY)))
			fmt.Fprintf(&tags, `\an5\move(%d,%d,%d,%d)`, rx0, ry0, rx1, ry1)
		} else if st.PosX != nil || st.PosY != nil {
			fmt.Fprintf(&tags, `\an5\pos(%.1f,%.1f)`, pxStatic, pyStatic)
		}

		if useInlineFad {
			fIn := maxInt64(0, minInt64(cl.FadeInMs, durMs))
			fOut := maxInt64(0, minInt64(cl.FadeOutMs, durMs))
			fmt.Fprintf(&tags, `\fad(%d,%d)`, fIn, fOut)
		} else if hasOp {
			op0, op1 := evalTrackInterval(ptsOp, t0, t1, fallbackOpacity)
			op0 *= evalClipFadeMultiplier(cl, t0)
			op1 *= evalClipFadeMultiplier(cl, t1)
			a0 := assAlphaByte(op0)
			a1 := assAlphaByte(op1)
			if a0 == a1 {
				fmt.Fprintf(&tags, `\alpha&H%02X&`, a0)
			} else {
				fmt.Fprintf(&tags, `\alpha&H%02X&\t(\alpha&H%02X&)`, a0, a1)
			}
		} else if cl.FadeInMs > 0 || cl.FadeOutMs > 0 {
			op0 := fallbackOpacity * evalClipFadeMultiplier(cl, t0)
			op1 := fallbackOpacity * evalClipFadeMultiplier(cl, t1)
			a0 := assAlphaByte(op0)
			a1 := assAlphaByte(op1)
			if a0 == a1 {
				fmt.Fprintf(&tags, `\alpha&H%02X&`, a0)
			} else {
				fmt.Fprintf(&tags, `\alpha&H%02X&\t(\alpha&H%02X&)`, a0, a1)
			}
		}

		body := escText
		if tags.Len() > 0 {
			body = fmt.Sprintf("{%s}%s", tags.String(), escText)
		}
		out = append(out, struct{ Start, End, Text string }{
			Start: sStr,
			End:   eStr,
			Text:  body,
		})
	}
	return out
}
