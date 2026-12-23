package editor

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"app/internal/config"
	"app/internal/contracts"
	domaineditor "app/internal/domain/editor"
	"app/internal/progress"
	"app/internal/runner"
)

var reLoudnormJSON = regexp.MustCompile(`(?s)\{[^{}]*"input_i"\s*:[^{}]*\}`)

type loudnormStats struct {
	InputI       string `json:"input_i"`
	InputTP      string `json:"input_tp"`
	InputLRA     string `json:"input_lra"`
	InputThresh  string `json:"input_thresh"`
	TargetOffset string `json:"target_offset"`
}

func parseLoudnormField(raw string, minVal, maxVal float64) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	v, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < minVal || v > maxVal {
		return "", false
	}
	return fmt.Sprintf("%.2f", v), true
}

// ParseLoudnormStats extracts and validates all 5 measured loudnorm JSON metrics from FFmpeg pass-1 stderr.
func ParseLoudnormStats(stderr string) (loudnormStats, bool) {
	matches := reLoudnormJSON.FindAllString(stderr, -1)
	if len(matches) == 0 {
		return loudnormStats{}, false
	}
	var st loudnormStats
	if err := json.Unmarshal([]byte(matches[len(matches)-1]), &st); err != nil {
		return loudnormStats{}, false
	}
	inputI, okI := parseLoudnormField(st.InputI, -99.0, 0.0)
	inputTP, okTP := parseLoudnormField(st.InputTP, -99.0, 99.0)
	inputLRA, okLRA := parseLoudnormField(st.InputLRA, 0.0, 99.0)
	inputThresh, okThresh := parseLoudnormField(st.InputThresh, -99.0, 0.0)
	targetOffset, okOff := parseLoudnormField(st.TargetOffset, -99.0, 99.0)
	if !okI || !okTP || !okLRA || !okThresh || !okOff {
		return loudnormStats{}, false
	}
	return loudnormStats{
		InputI:       inputI,
		InputTP:      inputTP,
		InputLRA:     inputLRA,
		InputThresh:  inputThresh,
		TargetOffset: targetOffset,
	}, true
}

func resolveTargetAspectDims(aspect string, curW, curH, maxDim int) (int, int) {
	w, h := curW, curH
	switch strings.TrimSpace(aspect) {
	case "16:9":
		w, h = 1920, 1080
	case "9:16":
		w, h = 1080, 1920
	case "1:1":
		w, h = 1080, 1080
	case "4:5":
		w, h = 1080, 1350
	case "4:3":
		w, h = 1440, 1080
	}
	if maxDim >= domaineditor.MinDim {
		if w > maxDim {
			w = maxDim
		}
		if h > maxDim {
			h = maxDim
		}
	}
	w -= w % 2
	h -= h % 2
	if w < domaineditor.MinDim {
		w = domaineditor.MinDim
	}
	if h < domaineditor.MinDim {
		h = domaineditor.MinDim
	}
	return w, h
}

// decomposeATempoFactors factors any positive speed into chained atempo stages within FFmpeg's [0.5..2.0] range.
func decomposeATempoFactors(speed float64) []float64 {
	if math.IsNaN(speed) || math.IsInf(speed, 0) || speed <= 0 {
		return []float64{1.0}
	}
	if speed < 0.1 {
		speed = 0.1
	}
	if speed > 16.0 {
		speed = 16.0
	}
	var factors []float64
	rem := speed
	for rem > 2.0+1e-6 {
		factors = append(factors, 2.0)
		rem /= 2.0
	}
	for rem < 0.5-1e-6 {
		factors = append(factors, 0.5)
		rem /= 0.5
	}
	if math.Abs(rem-1.0) > 1e-4 || len(factors) == 0 {
		factors = append(factors, rem)
	}
	return factors
}

func formatATempoChain(speed float64) string {
	factors := decomposeATempoFactors(speed)
	parts := make([]string, len(factors))
	for i, f := range factors {
		parts[i] = fmt.Sprintf("atempo=%.4f", f)
	}
	return strings.Join(parts, ",")
}

func mapFFmpegFadeCurve(c domaineditor.FadeCurve) string {
	switch c {
	case domaineditor.FadeExponential:
		return "exp"
	case domaineditor.FadeLogarithmic:
		return "log"
	case domaineditor.FadeEaseIn:
		// Slow start (t^2) matching frontend evaluateFadeCurve.
		return "qua"
	case domaineditor.FadeEaseOut:
		// Fast start, smooth finish (sin(pi*t/2)) matching frontend ease_out.
		return "qsin"
	case domaineditor.FadeSmooth, domaineditor.FadeSCurve:
		return "hsin"
	default:
		return "tri"
	}
}

func mapFFmpegXfadeTransition(k domaineditor.TransitionKind) string {
	switch k {
	case domaineditor.TransitionDipBlack:
		return "fadeblack"
	case domaineditor.TransitionDipWhite:
		return "fadewhite"
	case domaineditor.TransitionWipeLeft:
		return "wipeleft"
	case domaineditor.TransitionWipeRight:
		return "wiperight"
	default:
		return "fade"
	}
}

// buildGradeFilterSteps returns filtergraph nodes transforming inputLabel into outputLabel
// in WebGL2-parity order (exposure/WB -> contrast -> highlights/shadows -> saturation -> 3D LUT).
// Must run BEFORE scalePad/transform/opacity/fade=alpha=1 so alpha and letterbox padding stay untinted.
func buildGradeFilterSteps(inLabel, outLabel string, cl domaineditor.Clip, lutMap map[string]string) ([]string, bool) {
	if cl.Grade == nil {
		return nil, false
	}
	g := domaineditor.ResolveLookGrade(cl.Grade)
	lutPath := strings.TrimSpace(g.LUTPath)
	if lutPath != "" && len(lutMap) > 0 {
		if staged, ok := lutMap[filepath.Clean(lutPath)]; ok && strings.TrimSpace(staged) != "" {
			lutPath = staged
		}
	}
	lutIntensity := 0.0
	if lutPath != "" {
		if g.LUTIntensity != nil {
			lutIntensity = clampF(*g.LUTIntensity, 0.0, 1.0)
		} else {
			lutIntensity = 1.0
		}
	}
	hasLUT := lutPath != "" && lutIntensity > 0.005

	hasExpWB := math.Abs(g.Exposure) > 1e-4 || math.Abs(g.Temperature) > 1e-4 || math.Abs(g.Tint) > 1e-4
	hasContrast := math.Abs(g.Contrast) > 1e-4
	hasHiSh := math.Abs(g.Highlights) > 1e-4 || math.Abs(g.Shadows) > 1e-4
	hasSat := math.Abs(g.Saturation) > 1e-4

	if !hasExpWB && !hasContrast && !hasHiSh && !hasSat && !hasLUT {
		return nil, false
	}

	var filters []string
	cur := inLabel
	var preLUT []string

	if hasExpWB {
		expMul := math.Pow(2.0, clampF(g.Exposure, -3.0, 3.0))
		tempOff := clampF(g.Temperature, -1.0, 1.0) * 0.14
		tintOff := clampF(g.Tint, -1.0, 1.0) * 0.10
		rExpr := fmt.Sprintf("clip(val*%.6f+(%.6f)*maxval,minval,maxval)", expMul, tempOff)
		gExpr := fmt.Sprintf("clip(val*%.6f+(%.6f)*maxval,minval,maxval)", expMul, -tintOff)
		bExpr := fmt.Sprintf("clip(val*%.6f+(%.6f)*maxval,minval,maxval)", expMul, -tempOff)
		preLUT = append(preLUT, fmt.Sprintf("lutrgb=r='%s':g='%s':b='%s'", rExpr, gExpr, bExpr))
	}
	if hasContrast {
		con := clampF(1.0+g.Contrast, 0.0, 2.0)
		cExpr := fmt.Sprintf("clip((val-0.5*maxval)*%.4f+0.5*maxval,minval,maxval)", con)
		preLUT = append(preLUT, fmt.Sprintf("lutrgb=r='%s':g='%s':b='%s'", cExpr, cExpr, cExpr))
	}
	if hasHiSh {
		sh := clampF(g.Shadows*0.30, -1.0, 1.0)
		hi := clampF(g.Highlights*0.30, -1.0, 1.0)
		preLUT = append(preLUT, fmt.Sprintf("colorbalance=rs=%.3f:gs=%.3f:bs=%.3f:rh=%.3f:gh=%.3f:bh=%.3f",
			sh, sh, sh, hi, hi, hi))
	}
	// Apply saturation AFTER WB/contrast/highlights/shadows using native RGBA Rec.709 colorchannelmixer
	// so bw + temperature stays pure grayscale without forcing YUV conversion or stripping alpha.
	if hasSat {
		sat := clampF(1.0+g.Saturation, 0.0, 3.0)
		preLUT = append(preLUT, buildRGBASaturationFilters(sat)...)
	}

	if len(preLUT) > 0 {
		next := outLabel
		if hasLUT {
			next = outLabel + "_gpre"
		}
		filters = append(filters, fmt.Sprintf("[%s]%s[%s]", cur, strings.Join(preLUT, ","), next))
		cur = next
	}

	if hasLUT {
		lutEscaped := escapeFFmpegFilterPath(lutPath)
		if lutIntensity >= 0.995 {
			filters = append(filters, fmt.Sprintf("[%s]lut3d=file='%s'[%s]", cur, lutEscaped, outLabel))
		} else {
			dry := outLabel + "_ldry"
			wetIn := outLabel + "_lwin"
			wetOut := outLabel + "_lwout"
			filters = append(filters,
				fmt.Sprintf("[%s]split=2[%s][%s]", cur, dry, wetIn),
				fmt.Sprintf("[%s]lut3d=file='%s'[%s]", wetIn, lutEscaped, wetOut),
				fmt.Sprintf("[%s][%s]blend=all_expr='A*(1-%.4f)+B*%.4f'[%s]", dry, wetOut, lutIntensity, lutIntensity, outLabel),
			)
		}
	}
	return filters, true
}

// buildCropFilterPart returns the source crop filter expression to run BEFORE scalePad.
func buildRGBASaturationFilters(sat float64) []string {
	// colorchannelmixer coefficients must stay in [-2.0, 2.0]; for sat > 2.0 (up to 3.0),
	// split into two identical luminance-preserving stages of sqrt(sat) <= 1.7321.
	stage := func(s float64) string {
		inv := 1.0 - s
		const (
			lr = 0.2126
			lg = 0.7152
			lb = 0.0722
		)
		rr := clampF(inv*lr+s, -2.0, 2.0)
		rg := clampF(inv*lg, -2.0, 2.0)
		rb := clampF(inv*lb, -2.0, 2.0)
		gr := clampF(inv*lr, -2.0, 2.0)
		gg := clampF(inv*lg+s, -2.0, 2.0)
		gb := clampF(inv*lb, -2.0, 2.0)
		br := clampF(inv*lr, -2.0, 2.0)
		bg := clampF(inv*lg, -2.0, 2.0)
		bb := clampF(inv*lb+s, -2.0, 2.0)
		return fmt.Sprintf("colorchannelmixer=rr=%.4f:rg=%.4f:rb=%.4f:gr=%.4f:gg=%.4f:gb=%.4f:br=%.4f:bg=%.4f:bb=%.4f",
			rr, rg, rb, gr, gg, gb, br, bg, bb)
	}
	sat = clampF(sat, 0.0, 3.0)
	if sat <= 2.0 {
		return []string{stage(sat)}
	}
	sub := math.Sqrt(sat)
	f := stage(sub)
	return []string{f, f}
}

func buildCropFilterPart(cl domaineditor.Clip) string {
	if cl.Transform == nil {
		return ""
	}
	t := cl.Transform
	if t.CropLeft <= 0 && t.CropRight <= 0 && t.CropTop <= 0 && t.CropBottom <= 0 {
		return ""
	}
	cw := clampF(1.0-t.CropLeft-t.CropRight, 0.05, 1.0)
	ch := clampF(1.0-t.CropTop-t.CropBottom, 0.05, 1.0)
	cx := clampF(t.CropLeft, 0.0, 0.95)
	cy := clampF(t.CropTop, 0.0, 0.95)
	return fmt.Sprintf("crop=w='iw*%.4f':h='ih*%.4f':x='iw*%.4f':y='ih*%.4f'", cw, ch, cx, cy)
}

func evenDim(v float64) int {
	n := maxInt(2, int(math.Round(v)))
	n -= n % 2
	if n < 2 {
		return 2
	}
	return n
}

// buildTransformFilterSteps builds scale, animated ZoomMove (including < 1.0 scales and +X/+Y screen pan parity),
// keyframe-animated transform expressions, and rotation filters on an already aspect-fitted outW x outH rgba stream.
func buildTransformFilterSteps(inLbl, outLbl string, cl domaineditor.Clip, outW, outH int, fpsStr string) (steps []string, finalLbl string, posX, posY float64) {
	hasKF := hasAnyTransformKeyframe(cl.Keyframes)
	if cl.Transform == nil && !hasKF {
		return nil, inLbl, 0, 0
	}
	var t domaineditor.ClipTransform
	if cl.Transform != nil {
		t = *cl.Transform
	}
	posX = clampF(t.PosX, -2.0, 2.0)
	posY = clampF(t.PosY, -2.0, 2.0)

	baseScale := 1.0
	if t.Scale > 0 {
		baseScale = clampF(t.Scale, 0.1, 8.0)
	}
	durSec := float64(cl.DurationMs) / 1000.0
	if durSec <= 0.01 {
		durSec = 0.01
	}

	hasZoom := t.ZoomMove != nil && t.ZoomMove.Enabled
	hasRot := math.Abs(t.Rotation) > 1e-2

	if hasKF {
		scaleTr, hasScaleKF := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframeScale)
		posXTr, hasPosXKF := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframePosX)
		posYTr, hasPosYKF := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframePosY)
		rotTr, hasRotKF := findKeyframeTrack(cl.Keyframes, domaineditor.KeyframeRotation)

		scaleExpr := fmt.Sprintf("%.6f", baseScale)
		needsScale := math.Abs(baseScale-1.0) > 1e-3
		if hasScaleKF {
			scaleExpr = fmt.Sprintf("clip(%s,0.1,8.0)", buildKeyframeExpr(scaleTr, baseScale))
			needsScale = true
		} else if hasZoom {
			s0 := t.ZoomMove.StartScale
			if s0 <= 0 {
				s0 = 1.0
			}
			s1 := t.ZoomMove.EndScale
			if s1 <= 0 {
				s1 = s0
			}
			effS0 := clampF(baseScale*s0, 0.1, 8.0)
			effS1 := clampF(baseScale*s1, 0.1, 8.0)
			scaleExpr = fmt.Sprintf("(%.4f+(%.4f)*min(1,t/%.3f))", effS0, effS1-effS0, durSec)
			needsScale = true
		}

		rotExpr := fmt.Sprintf("%.4f", t.Rotation)
		needsRot := hasRot
		if hasRotKF {
			rotExpr = buildKeyframeExpr(rotTr, t.Rotation)
			needsRot = true
		}

		posXExpr := fmt.Sprintf("%.4f", posX)
		if hasPosXKF {
			posXExpr = buildKeyframeExpr(posXTr, posX)
		} else if hasZoom {
			x0 := posX + clampF(t.ZoomMove.StartX, -1.0, 1.0)
			x1 := posX + clampF(t.ZoomMove.EndX, -1.0, 1.0)
			posXExpr = fmt.Sprintf("(%.4f+(%.4f)*min(1,t/%.3f))", x0, x1-x0, durSec)
		}

		posYExpr := fmt.Sprintf("%.4f", posY)
		if hasPosYKF {
			posYExpr = buildKeyframeExpr(posYTr, posY)
		} else if hasZoom {
			y0 := posY + clampF(t.ZoomMove.StartY, -1.0, 1.0)
			y1 := posY + clampF(t.ZoomMove.EndY, -1.0, 1.0)
			posYExpr = fmt.Sprintf("(%.4f+(%.4f)*min(1,t/%.3f))", y0, y1-y0, durSec)
		}

		// Rotate before dynamic scale so rotate's init-time ow/oh stays constant for the fixed
		// outW x outH input and never crops later frames when scale(t) grows beyond scale(0).
		var fgChain []string
		if needsRot {
			fgChain = append(fgChain, fmt.Sprintf("rotate='(%s)*PI/180':c=black@0:ow='ceil(hypot(iw,ih)/2)*2':oh='ceil(hypot(iw,ih)/2)*2'", rotExpr))
		}
		if needsScale {
			fgChain = append(fgChain, fmt.Sprintf(
				"scale=w='trunc(max(2,iw*(%s))/2)*2':h='trunc(max(2,ih*(%s))/2)*2':eval=frame:flags=lanczos",
				scaleExpr, scaleExpr,
			))
		}

		fgLbl := inLbl
		if len(fgChain) > 0 {
			fgLbl = outLbl + "_kffg"
			steps = append(steps, fmt.Sprintf("[%s]%s[%s]", inLbl, strings.Join(fgChain, ","), fgLbl))
		}
		bgLbl := outLbl + "_kfbg"
		steps = append(steps,
			fmt.Sprintf("color=c=black@0:s=%dx%d:r=%s:d=%s,format=rgba[%s]", outW, outH, fpsStr, fmtSec(durSec), bgLbl),
			fmt.Sprintf("[%s][%s]overlay=x='(W-w)/2+%.4f*(%s)':y='(H-h)/2+%.4f*(%s)':format=rgb:eof_action=pass[%s]",
				bgLbl, fgLbl,
				float64(outW)*0.5, posXExpr,
				float64(outH)*0.5, posYExpr,
				outLbl,
			),
		)
		return steps, outLbl, 0, 0
	}

	if hasZoom {
		s0 := t.ZoomMove.StartScale
		if s0 <= 0 {
			s0 = 1.0
		}
		s1 := t.ZoomMove.EndScale
		if s1 <= 0 {
			s1 = s0
		}
		effS0 := clampF(baseScale*s0, 0.1, 8.0)
		effS1 := clampF(baseScale*s1, 0.1, 8.0)
		x0 := posX + clampF(t.ZoomMove.StartX, -1.0, 1.0)
		x1 := posX + clampF(t.ZoomMove.EndX, -1.0, 1.0)
		y0 := posY + clampF(t.ZoomMove.StartY, -1.0, 1.0)
		y1 := posY + clampF(t.ZoomMove.EndY, -1.0, 1.0)

		var fgChain []string
		if hasRot {
			rad := fmt.Sprintf("%.4f*PI/180", t.Rotation)
			fgChain = append(fgChain, fmt.Sprintf("rotate=%s:c=black@0:ow='rotw(%s)':oh='roth(%s)'", rad, rad, rad))
		}
		fgChain = append(fgChain, fmt.Sprintf(
			"scale=w='trunc(max(2,iw*(%.4f+(%.4f)*min(1,t/%.3f)))/2)*2':h='trunc(max(2,ih*(%.4f+(%.4f)*min(1,t/%.3f)))/2)*2':eval=frame:flags=lanczos",
			effS0, effS1-effS0, durSec,
			effS0, effS1-effS0, durSec,
		))

		fgLbl := outLbl + "_zfg"
		bgLbl := outLbl + "_zbg"
		steps = append(steps,
			fmt.Sprintf("[%s]%s[%s]", inLbl, strings.Join(fgChain, ","), fgLbl),
			fmt.Sprintf("color=c=black@0:s=%dx%d:r=%s:d=%s,format=rgba[%s]", outW, outH, fpsStr, fmtSec(durSec), bgLbl),
			fmt.Sprintf("[%s][%s]overlay=x='(W-w)/2+%.4f*(%.4f+(%.4f)*min(1,t/%.3f))':y='(H-h)/2+%.4f*(%.4f+(%.4f)*min(1,t/%.3f))':format=rgb:eof_action=pass[%s]",
				bgLbl, fgLbl,
				float64(outW)*0.5, x0, x1-x0, durSec,
				float64(outH)*0.5, y0, y1-y0, durSec,
				outLbl,
			),
		)
		// Total posX/posY + ZoomMove pan is already baked onto the outW x outH transparent frame.
		return steps, outLbl, 0, 0
	}

	hasScale := math.Abs(baseScale-1.0) > 1e-3
	if !hasScale && !hasRot {
		return nil, inLbl, posX, posY
	}

	if hasScale && hasRot {
		sw := evenDim(float64(outW) * baseScale)
		sh := evenDim(float64(outH) * baseScale)
		rad := fmt.Sprintf("%.4f*PI/180", t.Rotation)
		fgLbl := outLbl + "_tfg"
		bgLbl := outLbl + "_tbg"
		steps = append(steps,
			fmt.Sprintf("[%s]scale=%d:%d:flags=lanczos,rotate=%s:c=black@0:ow='rotw(%s)':oh='roth(%s)'[%s]",
				inLbl, sw, sh, rad, rad, rad, fgLbl),
			fmt.Sprintf("color=c=black@0:s=%dx%d:r=%s:d=%s,format=rgba[%s]", outW, outH, fpsStr, fmtSec(durSec), bgLbl),
			fmt.Sprintf("[%s][%s]overlay=(W-w)/2:(H-h)/2:format=rgb:eof_action=pass[%s]", bgLbl, fgLbl, outLbl),
		)
		return steps, outLbl, posX, posY
	}

	var parts []string
	if hasScale {
		if baseScale > 1.0 {
			if math.Abs(posX) < 1e-3 && math.Abs(posY) < 1e-3 {
				parts = append(parts, fmt.Sprintf("crop=w='iw/%.4f':h='ih/%.4f':x='(iw-ow)/2':y='(ih-oh)/2',scale=%d:%d:flags=lanczos", baseScale, baseScale, outW, outH))
			} else {
				sw := evenDim(float64(outW) * baseScale)
				sh := evenDim(float64(outH) * baseScale)
				fgLbl := outLbl + "_zpan"
				bgLbl := outLbl + "_zpanbg"
				steps = append(steps,
					fmt.Sprintf("[%s]scale=%d:%d:flags=lanczos[%s]", inLbl, sw, sh, fgLbl),
					fmt.Sprintf("color=c=black@0:s=%dx%d:r=%s:d=%s,format=rgba[%s]", outW, outH, fpsStr, fmtSec(durSec), bgLbl),
					fmt.Sprintf("[%s][%s]overlay=x='(W-w)/2+%.4f':y='(H-h)/2+%.4f':format=rgb:eof_action=pass[%s]",
						bgLbl, fgLbl, float64(outW)*0.5*posX, float64(outH)*0.5*posY, outLbl),
				)
				return steps, outLbl, 0, 0
			}
		} else {
			sw := evenDim(float64(outW) * baseScale)
			sh := evenDim(float64(outH) * baseScale)
			parts = append(parts, fmt.Sprintf("scale=%d:%d:flags=lanczos,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black@0", sw, sh, outW, outH))
		}
	}
	if hasRot {
		parts = append(parts, fmt.Sprintf("rotate=%.4f*PI/180:c=black@0:ow=iw:oh=ih", t.Rotation))
	}
	steps = append(steps, fmt.Sprintf("[%s]%s[%s]", inLbl, strings.Join(parts, ","), outLbl))
	return steps, outLbl, posX, posY
}

func assPlayRes(outW, outH int) (int, int) {
	const playResY = 1080
	w := maxInt(1, outW)
	h := maxInt(1, outH)
	playResX := maxInt(2, int(math.Round(float64(playResY)*float64(w)/float64(h))))
	return playResX, playResY
}

func sanitizeASSFontFamily(raw string) string {
	cleaned := strings.NewReplacer(
		"\r", "",
		"\n", "",
		",", "",
		"[", "",
		"]", "",
		"{", "",
		"}", "",
		`\`, "",
	).Replace(strings.TrimSpace(raw))
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return "Arial"
	}
	return cleaned
}

func escapeASSText(raw string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	escaped := strings.NewReplacer(
		`\`, `\\`,
		"{", `\{`,
		"}", `\}`,
	).Replace(norm)
	return strings.ReplaceAll(escaped, "\n", `\N`)
}

func assColorToTag(assColour string) string {
	if len(assColour) == 10 && strings.HasPrefix(assColour, "&H") {
		return "&H" + assColour[4:] + "&"
	}
	return "&HFFFFFF&"
}

func buildCaptionEventsASS(captions *domaineditor.CaptionTrack, playResX, playResY int) (styleLine string, events []string) {
	if captions == nil || !captions.Enabled || len(captions.Blocks) == 0 {
		return "", nil
	}
	st := captions.Style
	font := sanitizeASSFontFamily(st.FontFamily)
	fontSize := st.FontSize
	if fontSize <= 0 {
		fontSize = maxInt(26, playResY/20)
	}
	primCol := hexColorToASS(st.Color, 1.0, "&H00FFFFFF")
	hiCol := hexColorToASS(st.HighlightColor, 1.0, "&H0015CCFA")
	backCol := hexColorToASS(st.BgColor, 0.72, "&H80000000")
	primTag := assColorToTag(primCol)
	hiTag := assColorToTag(hiCol)

	borderStyle := 1
	outlineW := 3
	if strings.TrimSpace(st.BgColor) != "" {
		borderStyle = 3
		outlineW = 8
	}
	styleLine = fmt.Sprintf("Style: Captions,%s,%d,%s,%s,&H00000000,%s,-1,0,0,0,100,100,0,0,%d,%d,0,2,48,48,48,1",
		font, fontSize, primCol, primCol, backCol, borderStyle, outlineW)

	posY := st.PosY
	if posY <= 0 || posY > 1 {
		posY = 0.86
	}
	py := posY * float64(playResY)
	px := float64(playResX) * 0.5

	for _, blk := range captions.Blocks {
		txt := strings.TrimSpace(blk.Text)
		if txt == "" && len(blk.Words) == 0 {
			continue
		}
		if len(blk.Words) == 0 {
			esc := escapeASSText(txt)
			body := fmt.Sprintf(`{\an5\pos(%.1f,%.1f)}%s`, px, py, esc)
			events = append(events, fmt.Sprintf("Dialogue: 1,%s,%s,Captions,,0,0,0,,%s",
				formatASSTime(blk.StartMs), formatASSTime(blk.EndMs), body))
			continue
		}

		escapedWords := make([]string, len(blk.Words))
		for wi, w := range blk.Words {
			escapedWords[wi] = escapeASSText(strings.TrimSpace(w.Text))
		}
		formatLine := func(activeIdx int) string {
			var wb strings.Builder
			fmt.Fprintf(&wb, `{\an5\pos(%.1f,%.1f)}`, px, py)
			for wi, ew := range escapedWords {
				if wi > 0 {
					wb.WriteString(" ")
				}
				if wi == activeIdx {
					fmt.Fprintf(&wb, `{\1c%s}%s`, hiTag, ew)
					if wi+1 < len(escapedWords) {
						fmt.Fprintf(&wb, `{\1c%s}`, primTag)
					}
				} else {
					wb.WriteString(ew)
				}
			}
			return wb.String()
		}

		emitSlice := func(sMs, eMs int64, activeIdx int) {
			if eMs <= sMs {
				return
			}
			sStr := formatASSTime(sMs)
			eStr := formatASSTime(eMs)
			if sStr == eStr {
				return
			}
			events = append(events, fmt.Sprintf("Dialogue: 1,%s,%s,Captions,,0,0,0,,%s",
				sStr, eStr, formatLine(activeIdx)))
		}

		cursor := blk.StartMs
		for wi, w := range blk.Words {
			ws := maxInt64(cursor, w.StartMs)
			we := minInt64(blk.EndMs, w.EndMs)
			if ws > cursor {
				emitSlice(cursor, ws, -1)
			}
			if we > ws {
				emitSlice(ws, we, wi)
				cursor = we
			}
		}
		if blk.EndMs > cursor {
			emitSlice(cursor, blk.EndMs, -1)
		}
	}
	return styleLine, events
}

func sliceCaptionsWindow(captions *domaineditor.CaptionTrack, wStart, wEnd int64) *domaineditor.CaptionTrack {
	if captions == nil || !captions.Enabled || len(captions.Blocks) == 0 {
		return nil
	}
	var outBlocks []domaineditor.CaptionBlock
	for _, blk := range captions.Blocks {
		ovStart := maxInt64(blk.StartMs, wStart)
		ovEnd := minInt64(blk.EndMs, wEnd)
		if ovEnd <= ovStart {
			continue
		}
		nb := domaineditor.CaptionBlock{
			ID:      blk.ID,
			ClipID:  blk.ClipID,
			StartMs: ovStart - wStart,
			EndMs:   ovEnd - wStart,
			Text:    blk.Text,
		}
		if len(blk.Words) > 0 {
			var texts []string
			for _, w := range blk.Words {
				ws := maxInt64(w.StartMs, ovStart)
				we := minInt64(w.EndMs, ovEnd)
				if we > ws {
					nb.Words = append(nb.Words, domaineditor.CaptionWord{
						Text:    w.Text,
						StartMs: ws - wStart,
						EndMs:   we - wStart,
					})
					if wt := strings.TrimSpace(w.Text); wt != "" {
						texts = append(texts, wt)
					}
				}
			}
			if len(nb.Words) == 0 {
				continue
			}
			nb.Text = strings.Join(texts, " ")
		}
		outBlocks = append(outBlocks, nb)
	}
	if len(outBlocks) == 0 {
		return nil
	}
	return &domaineditor.CaptionTrack{
		Enabled: true,
		Style:   captions.Style,
		Blocks:  outBlocks,
	}
}

func applyTwoPassLoudnorm(
	ctx context.Context,
	o Options,
	ffmpegPath string,
	inPath string,
	outPath string,
	targetLUFS float64,
	settings exportSettings,
) error {
	progress.Report(ctx, progress.Update{
		Percent: 94,
		Message: "Mastering audio loudness…",
		Key:     "editor.progress.loudness",
	})
	timeout := config.ResolveStudioConfig(o.StudioConfig).FFmpegTimeout
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Pass 1: measure integrated LUFS / LRA / True Peak.
	afMeasure := fmt.Sprintf("loudnorm=I=%.1f:TP=-1.5:LRA=11:print_format=json", targetLUFS)
	res1, err := runner.RunWithOptions(runCtx, ffmpegPath, []string{
		"-y", "-i", inPath, "-vn", "-af", afMeasure, "-f", "null", "-",
	}, runner.RunOptions{})

	var afApply string
	if err == nil && res1 != nil {
		if stats, ok := ParseLoudnormStats(res1.Stderr); ok {
			afApply = fmt.Sprintf(
				"loudnorm=I=%.1f:TP=-1.5:LRA=11:measured_I=%s:measured_TP=%s:measured_LRA=%s:measured_thresh=%s:offset=%s:linear=true",
				targetLUFS, stats.InputI, stats.InputTP, stats.InputLRA, stats.InputThresh, stats.TargetOffset,
			)
		}
	}
	if afApply == "" {
		afApply = fmt.Sprintf("loudnorm=I=%.1f:TP=-1.5:LRA=11", targetLUFS)
	}

	studioCfg := config.ResolveStudioConfig(o.StudioConfig)
	args := []string{"-y", "-i", inPath}
	if settings.IsAudioOnly {
		args = append(args, "-vn")
	} else {
		args = append(args, "-c:v", "copy")
	}
	args = append(args, "-af", afApply)
	args = append(args, resolveAudioExportArgs(settings, studioCfg)...)
	if settings.Format == "" || settings.Format == contracts.EditorFormatMP4H264 || settings.Format == contracts.EditorFormatMOVProRes {
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, outPath)

	res2, err2 := runner.RunWithOptions(runCtx, ffmpegPath, args, runner.RunOptions{})
	if err2 != nil {
		if res2 != nil && res2.Stderr != "" {
			return fmt.Errorf("%w: %s", err2, lastLines(res2.Stderr, 10))
		}
		return err2
	}
	return nil
}

func appendReframeFilter(filters []string, inLabel, outLabel string, seqW, seqH, targetW, targetH int, rx, ry float64, sharpen bool) []string {
	rx = clampF(rx, -1.0, 1.0)
	ry = clampF(ry, -1.0, 1.0)
	flags := "lanczos"
	sharpenPart := ""
	if sharpen {
		flags = "lanczos+accurate_rnd+full_chroma_int"
		sharpenPart = ",unsharp=5:5:0.45:5:5:0.0"
	}
	filters = append(filters, fmt.Sprintf(
		"[%s]scale=%d:%d:force_original_aspect_ratio=increase:flags=%s,crop=%d:%d:(iw-%d)*(0.5+0.5*%.4f):(ih-%d)*(0.5+0.5*%.4f),setsar=1%s[%s]",
		inLabel, targetW, targetH, flags, targetW, targetH, targetW, rx, targetH, ry, sharpenPart, outLabel,
	))
	_ = seqW
	_ = seqH
	return filters
}

func rampSegments(ms int64, fps float64) int {
	return min(16, max(1, int(float64(ms)*fps/1000)))
}

// buildClipVideoSpeedSteps builds ONLY temporal video filtering (trim/freeze/reverse/speed/SpeedRamp)
// before color grade, crop, scalePad, transform, opacity, and fades.
func buildClipVideoSpeedSteps(outLabel string, inIdx int, cl domaineditor.Clip, fps float64) []string {
	durMs := cl.DurationMs
	durSec := float64(durMs) / 1000.0
	srcStartSec := float64(cl.SourceStartMs) / 1000.0

	if cl.SpeedRamp != nil && len(cl.SpeedRamp.Points) > 0 && !cl.Freeze {
		segs := rampSegments(durMs, fps)
		var steps []string
		segLabels := make([]string, 0, segs)

		if !cl.Reversed {
			curSrcSec := srcStartSec
			for si := 0; si < segs; si++ {
				t0Ratio := float64(si) / float64(segs)
				t1Ratio := float64(si+1) / float64(segs)
				midRatio := (t0Ratio + t1Ratio) * 0.5
				segSpd := domaineditor.EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, midRatio)
				segDurSec := (t1Ratio - t0Ratio) * durSec
				srcDeltaSec := segDurSec * segSpd
				if srcDeltaSec < 1e-4 {
					srcDeltaSec = 1e-4
				}
				s0Sec := curSrcSec
				s1Sec := curSrcSec + srcDeltaSec
				curSrcSec = s1Sec

				sl := fmt.Sprintf("%s_sr%d", outLabel, si)
				segLabels = append(segLabels, "["+sl+"]")
				steps = append(steps, fmt.Sprintf("[%d:v]trim=start=%s:end=%s,setpts=(PTS-STARTPTS)/%.4f[%s]",
					inIdx, fmtSecMicro(s0Sec), fmtSecMicro(s1Sec), segSpd, sl))
			}
		} else {
			var totalSrcSpanSec float64
			for si := 0; si < segs; si++ {
				midRatio := (float64(si) + 0.5) / float64(segs)
				segSpd := domaineditor.EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, midRatio)
				totalSrcSpanSec += (durSec / float64(segs)) * segSpd
			}
			curSrcSec := srcStartSec + totalSrcSpanSec
			for si := 0; si < segs; si++ {
				t0Ratio := float64(si) / float64(segs)
				t1Ratio := float64(si+1) / float64(segs)
				revMidRatio := 1.0 - (t0Ratio+t1Ratio)*0.5
				segSpd := domaineditor.EvaluateSpeedRamp(cl.Speed, cl.SpeedRamp, revMidRatio)
				segDurSec := (t1Ratio - t0Ratio) * durSec
				srcDeltaSec := segDurSec * segSpd
				if srcDeltaSec < 1e-4 {
					srcDeltaSec = 1e-4
				}
				s1Sec := curSrcSec
				s0Sec := math.Max(0, curSrcSec-srcDeltaSec)
				curSrcSec = s0Sec
				if s1Sec <= s0Sec {
					s1Sec = s0Sec + 1e-4
				}

				sl := fmt.Sprintf("%s_sr%d", outLabel, si)
				segLabels = append(segLabels, "["+sl+"]")
				steps = append(steps, fmt.Sprintf("[%d:v]trim=start=%s:end=%s,setpts=PTS-STARTPTS,reverse,setpts=(PTS-STARTPTS)/%.4f[%s]",
					inIdx, fmtSecMicro(s0Sec), fmtSecMicro(s1Sec), segSpd, sl))
			}
		}

		steps = append(steps, fmt.Sprintf("%sconcat=n=%d:v=1:a=0[%s]", strings.Join(segLabels, ""), len(segLabels), outLabel))
		return steps
	}

	if cl.Freeze {
		return []string{
			fmt.Sprintf("[%d:v]trim=start=%s,trim=end_frame=1,setpts=PTS-STARTPTS,tpad=stop_mode=clone:stop_duration=%s,trim=duration=%s[%s]",
				inIdx, fmtSec(srcStartSec), fmtSec(durSec), fmtSec(durSec), outLabel),
		}
	}

	spd := 1.0
	if cl.Speed != nil && *cl.Speed > 0 {
		spd = clampF(*cl.Speed, 0.1, 16.0)
	}
	srcEndSec := srcStartSec + durSec*spd
	trimSpec := fmt.Sprintf("trim=start=%s:end=%s,setpts=PTS-STARTPTS", fmtSec(srcStartSec), fmtSec(srcEndSec))
	if cl.Reversed {
		trimSpec += ",reverse,setpts=PTS-STARTPTS"
	}
	if math.Abs(spd-1.0) > 1e-3 {
		trimSpec += fmt.Sprintf(",setpts=PTS/%.4f", spd)
	}
	return []string{fmt.Sprintf("[%d:v]%s[%s]", inIdx, trimSpec, outLabel)}
}

func appendVideoFadeSteps(chainHead string, cl domaineditor.Clip, outLabel string) string {
	var fades []string
	durSec := float64(cl.DurationMs) / 1000.0
	if cl.FadeInMs > 0 {
		d := clampF(float64(cl.FadeInMs)/1000.0, 0.01, durSec)
		fades = append(fades, fmt.Sprintf("fade=t=in:st=0:d=%.3f:alpha=1", d))
	}
	if cl.FadeOutMs > 0 {
		d := clampF(float64(cl.FadeOutMs)/1000.0, 0.01, durSec)
		st := math.Max(0, durSec-d)
		fades = append(fades, fmt.Sprintf("fade=t=out:st=%.3f:d=%.3f:alpha=1", st, d))
	}
	if len(fades) == 0 {
		return chainHead + "[" + outLabel + "]"
	}
	return chainHead + "," + strings.Join(fades, ",") + "[" + outLabel + "]"
}

func appendTrackVideoWithTransitions(
	prevBaseLabel string,
	trackPrefix string,
	clips []domaineditor.Clip,
	emitRawClip func(cl domaineditor.Clip, lbl string, outW, outH int) (posX, posY float64, ok bool),
	filters *[]string,
	seqW, seqH int,
	fps float64,
) string {
	frameMs := 1000 / max(1.0, fps)
	curBase := prevBaseLabel
	if len(clips) == 0 {
		return curBase
	}

	type renderedClip struct {
		clip  domaineditor.Clip
		label string
		posX  float64
		posY  float64
	}

	var rendered []renderedClip
	for i, cl := range clips {
		lbl := fmt.Sprintf("%s_c%d", trackPrefix, i+1)
		px, py, ok := emitRawClip(cl, lbl, seqW, seqH)
		if !ok {
			continue
		}
		rendered = append(rendered, renderedClip{clip: cl, label: lbl, posX: px, posY: py})
	}
	if len(rendered) == 0 {
		return curBase
	}

	intro := func(rc renderedClip) string {
		preFilter := fmt.Sprintf("[%s]", rc.label)
		if float64(rc.clip.DurationMs) > frameMs && rc.clip.TransitionIn != nil && rc.clip.TransitionIn.DurationMs > 0 {
			td := clampF(float64(rc.clip.TransitionIn.DurationMs)/1000.0, 0.05, float64(rc.clip.DurationMs)/1000.0)
			switch rc.clip.TransitionIn.Kind {
			case domaineditor.TransitionDipBlack:
				preFilter += fmt.Sprintf("fade=t=in:st=0:d=%.3f:color=black,", td)
			case domaineditor.TransitionDipWhite:
				preFilter += fmt.Sprintf("fade=t=in:st=0:d=%.3f:color=white,", td)
			default:
				preFilter += fmt.Sprintf("fade=t=in:st=0:d=%.3f:alpha=1,", td)
			}
		}
		return preFilter
	}
	// Group contiguous touching clips (or <=50ms snap gap) linked by TransitionIn into an xfade sequence.
	idx := 0
	groupNum := 0
	for idx < len(rendered) {
		groupNum++
		anchor := rendered[idx]
		group := []renderedClip{anchor}
		lastEnd := anchor.clip.StartMs + anchor.clip.DurationMs
		j := idx + 1
		for j < len(rendered) {
			nxt := rendered[j]
			gap := nxt.clip.StartMs - lastEnd
			if nxt.clip.TransitionIn != nil && nxt.clip.TransitionIn.DurationMs > 0 && float64(nxt.clip.DurationMs) > frameMs && gap >= -1 && gap <= 50 {
				group = append(group, nxt)
				lastEnd = nxt.clip.StartMs + nxt.clip.DurationMs
				j++
			} else {
				break
			}
		}

		if len(group) == 1 {
			rc := group[0]
			startSec := float64(rc.clip.StartMs) / 1000.0
			endSec := float64(rc.clip.StartMs+rc.clip.DurationMs) / 1000.0
			shifted := rc.label + "_ts"
			preFilter := intro(rc)
			*filters = append(*filters, fmt.Sprintf("%ssetpts=PTS-STARTPTS+%s/TB[%s]", preFilter, fmtSec(startSec), shifted))
			ox, oy := overlayXYExpr(seqW, seqH, rc.posX, rc.posY)
			nextBase := fmt.Sprintf("%s_ov_%d", trackPrefix, groupNum)
			*filters = append(*filters, fmt.Sprintf("[%s][%s]overlay=%s:%s:enable='between(t,%s,%s)':eof_action=pass[%s]",
				curBase, shifted, ox, oy, fmtSec(startSec), fmtSec(endSec), nextBase))
			curBase = nextBase
			idx = j
			continue
		}

		// Multi-clip xfade chain preserving exact start & end timing (including small gaps > 1ms).
		// Apply each translation on its own transparent canvas before blending.
		for i, rc := range group {
			prefix := "[" + rc.label + "]"
			if i == 0 {
				prefix = intro(rc)
			}
			dx := int(math.Round(rc.posX * float64(seqW) * 0.5))
			dy := int(math.Round(rc.posY * float64(seqH) * 0.5))
			if dx != 0 || dy != 0 {
				prefix += fmt.Sprintf("format=rgba,pad=%d:%d:%d:%d:black@0,crop=%d:%d:%d:%d,", seqW+max(dx, -dx), seqH+max(dy, -dy), max(0, dx), max(0, dy), seqW, seqH, max(0, -dx), max(0, -dy))
			}
			if strings.HasSuffix(prefix, ",") {
				group[i].label = rc.label + "_placed"
				*filters = append(*filters, prefix+"null["+group[i].label+"]")
			}
		}
		chainLbl := group[0].label
		chainStartMs := group[0].clip.StartMs
		prevClipEndMs := group[0].clip.StartMs + group[0].clip.DurationMs
		chainDurSec := float64(group[0].clip.DurationMs) / 1000.0
		for k := 1; k < len(group); k++ {
			nextRC := group[k]
			trSpec := nextRC.clip.TransitionIn
			gapMs := nextRC.clip.StartMs - prevClipEndMs
			gapSec := 0.0
			if gapMs > 1 {
				gapSec = float64(gapMs) / 1000.0
			}
			tDurSec := min(max(0.05, float64(trSpec.DurationMs)/1000), max(frameMs/1000, min(chainDurSec, float64(nextRC.clip.DurationMs)/1000)*0.8))
			paddedPrev := fmt.Sprintf("%s_pad%d", nextRC.label, k)
			*filters = append(*filters, fmt.Sprintf("[%s]tpad=stop_mode=clone:stop_duration=%.3f[%s]", chainLbl, tDurSec+gapSec, paddedPrev))
			xfName := mapFFmpegXfadeTransition(trSpec.Kind)
			outXF := fmt.Sprintf("%s_xf%d", nextRC.label, k)
			offsetSec := chainDurSec + gapSec
			*filters = append(*filters, fmt.Sprintf("[%s][%s]xfade=transition=%s:duration=%.3f:offset=%.3f[%s]",
				paddedPrev, nextRC.label, xfName, tDurSec, offsetSec, outXF))
			chainLbl = outXF
			chainDurSec = offsetSec + float64(nextRC.clip.DurationMs)/1000.0
			prevClipEndMs = nextRC.clip.StartMs + nextRC.clip.DurationMs
		}

		startSec := float64(chainStartMs) / 1000.0
		endSec := startSec + chainDurSec
		shifted := chainLbl + "_ts"
		*filters = append(*filters, fmt.Sprintf("[%s]setpts=PTS-STARTPTS+%s/TB[%s]", chainLbl, fmtSec(startSec), shifted))
		ox, oy := "0", "0"
		nextBase := fmt.Sprintf("%s_ov_%d", trackPrefix, groupNum)
		*filters = append(*filters, fmt.Sprintf("[%s][%s]overlay=%s:%s:enable='between(t,%s,%s)':eof_action=pass[%s]",
			curBase, shifted, ox, oy, fmtSec(startSec), fmtSec(endSec), nextBase))
		curBase = nextBase
		idx = j
	}
	return curBase
}

func overlayXYExpr(seqW, seqH int, posX, posY float64) (string, string) {
	if math.Abs(posX) < 1e-4 && math.Abs(posY) < 1e-4 {
		return "0", "0"
	}
	dx := int(math.Round(posX * float64(seqW) * 0.5))
	dy := int(math.Round(posY * float64(seqH) * 0.5))
	return strconv.Itoa(dx), strconv.Itoa(dy)
}

func checkLUTFile(_ context.Context, lutPath string, maxLUTBytes int64) error {
	if hasControlChars(lutPath) {
		return fmt.Errorf("LUT path contains invalid control characters")
	}
	clean := filepath.Clean(strings.TrimSpace(lutPath))
	if clean == "" || clean == "." {
		return nil
	}
	if !strings.EqualFold(filepath.Ext(clean), ".cube") {
		return fmt.Errorf("LUT file %q must have .cube extension", filepath.Base(clean))
	}
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() || !info.Mode().IsRegular() {
		return fmt.Errorf("LUT file not found: %s", filepath.Base(clean))
	}
	if info.Size() <= 0 || (maxLUTBytes > 0 && info.Size() > maxLUTBytes) {
		return fmt.Errorf("LUT file %s is empty or exceeds size limit", filepath.Base(clean))
	}
	return nil
}

func hasControlChars(s string) bool {
	return strings.ContainsAny(s, "\r\n\x00")
}

func fmtSecMicro(sec float64) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	return fmt.Sprintf("%.6f", sec)
}

func clampF(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
