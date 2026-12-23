package editor

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"app/internal/apperr"
)

// MaxKeyframesPerProperty caps keyframe count per property track on a single clip.
const MaxKeyframesPerProperty = 64

// KeyframeProperty identifies an animatable clip property track.
type KeyframeProperty string

const (
	KeyframePosX     KeyframeProperty = "pos_x"
	KeyframePosY     KeyframeProperty = "pos_y"
	KeyframeScale    KeyframeProperty = "scale"
	KeyframeRotation KeyframeProperty = "rotation"
	KeyframeOpacity  KeyframeProperty = "opacity"
	KeyframeGainDB   KeyframeProperty = "gain_db"
)

// KeyframeProperties returns all supported keyframe property identifiers in canonical order.
func KeyframeProperties() []KeyframeProperty {
	return []KeyframeProperty{
		KeyframePosX,
		KeyframePosY,
		KeyframeScale,
		KeyframeRotation,
		KeyframeOpacity,
		KeyframeGainDB,
	}
}

// Valid reports whether p is a supported keyframe property.
func (p KeyframeProperty) Valid() bool {
	switch p {
	case KeyframePosX, KeyframePosY, KeyframeScale, KeyframeRotation, KeyframeOpacity, KeyframeGainDB:
		return true
	default:
		return false
	}
}

// KeyframeEasing selects the interpolation curve from a keyframe point to the next point.
type KeyframeEasing string

const (
	EaseLinear KeyframeEasing = "linear"
	EaseIn     KeyframeEasing = "ease_in"
	EaseOut    KeyframeEasing = "ease_out"
	EaseInOut  KeyframeEasing = "ease_in_out"
	EaseHold   KeyframeEasing = "hold"
)

// KeyframeEasings returns all supported keyframe easing curves in canonical order.
func KeyframeEasings() []KeyframeEasing {
	return []KeyframeEasing{
		EaseLinear,
		EaseIn,
		EaseOut,
		EaseInOut,
		EaseHold,
	}
}

// Valid reports whether e is a supported keyframe easing curve.
func (e KeyframeEasing) Valid() bool {
	switch e {
	case EaseLinear, EaseIn, EaseOut, EaseInOut, EaseHold:
		return true
	default:
		return false
	}
}

// KeyframePoint defines a clip-local timestamped value and outgoing interpolation curve.
type KeyframePoint struct {
	TimeMs int64          `json:"time_ms"`
	Value  float64        `json:"value"`
	Easing KeyframeEasing `json:"easing,omitempty"`
}

// KeyframeTrack stores ordered keyframe points for one animatable clip property.
type KeyframeTrack struct {
	Property KeyframeProperty `json:"property"`
	Points   []KeyframePoint  `json:"points"`
}

func keyframeBounds(clipKind ClipKind, prop KeyframeProperty) (minVal, maxVal float64, allowed bool) {
	switch clipKind {
	case ClipAudio:
		if prop == KeyframeGainDB {
			return MinGainDB, MaxGainDB, true
		}
		return 0, 0, false
	case ClipText:
		switch prop {
		case KeyframePosX, KeyframePosY, KeyframeOpacity:
			return 0, 1, true
		default:
			return 0, 0, false
		}
	case ClipVideo, ClipImage, ClipSolid:
		switch prop {
		case KeyframePosX, KeyframePosY:
			return -2, 2, true
		case KeyframeScale:
			return 0.1, 8.0, true
		case KeyframeRotation:
			return -360, 360, true
		case KeyframeOpacity:
			return 0, 1, true
		case KeyframeGainDB:
			if clipKind == ClipVideo {
				return MinGainDB, MaxGainDB, true
			}
			return 0, 0, false
		default:
			return 0, 0, false
		}
	default:
		return 0, 0, false
	}
}

func dedupKeyframePoints(pts []KeyframePoint) []KeyframePoint {
	if len(pts) <= 1 {
		return pts
	}
	out := make([]KeyframePoint, 0, len(pts))
	for _, pt := range pts {
		if len(out) > 0 && out[len(out)-1].TimeMs == pt.TimeMs {
			out[len(out)-1] = pt
			continue
		}
		out = append(out, pt)
	}
	return out
}

func prepareSortedKeyframePoints(pts []KeyframePoint) []KeyframePoint {
	if len(pts) == 0 {
		return nil
	}
	sortedAndUnique := true
	for i := 1; i < len(pts); i++ {
		if pts[i].TimeMs <= pts[i-1].TimeMs {
			sortedAndUnique = false
			break
		}
	}
	if sortedAndUnique {
		return pts
	}
	cp := slices.Clone(pts)
	slices.SortStableFunc(cp, func(a, b KeyframePoint) int {
		return cmp.Compare(a.TimeMs, b.TimeMs)
	})
	return dedupKeyframePoints(cp)
}

func evalKeyframeSegmentAt(pts []KeyframePoint, tMs int64) (float64, KeyframeEasing) {
	if tMs <= pts[0].TimeMs {
		return pts[0].Value, pts[0].Easing
	}
	last := pts[len(pts)-1]
	if tMs >= last.TimeMs {
		return last.Value, last.Easing
	}
	for i := 1; i < len(pts); i++ {
		p1 := pts[i]
		if tMs == p1.TimeMs {
			return p1.Value, p1.Easing
		}
		if tMs < p1.TimeMs {
			p0 := pts[i-1]
			span := p1.TimeMs - p0.TimeMs
			if span <= 0 {
				return p1.Value, p1.Easing
			}
			if p0.Easing == EaseHold {
				return p0.Value, p0.Easing
			}
			u := float64(tMs-p0.TimeMs) / float64(span)
			var factor float64
			switch p0.Easing {
			case EaseIn:
				factor = u * u
			case EaseOut:
				inv := 1.0 - u
				factor = 1.0 - inv*inv
			case EaseInOut:
				factor = u * u * (3.0 - 2.0*u)
			default: // EaseLinear or ""
				factor = u
			}
			return p0.Value + (p1.Value-p0.Value)*factor, p0.Easing
		}
	}
	return last.Value, last.Easing
}

// EvaluateKeyframeTrack evaluates a single property track at clip-local tMs, returning fallback when empty.
func EvaluateKeyframeTrack(track KeyframeTrack, tMs int64, fallback float64) float64 {
	pts := prepareSortedKeyframePoints(track.Points)
	if len(pts) == 0 {
		return fallback
	}
	val, _ := evalKeyframeSegmentAt(pts, tMs)
	return val
}

// EvaluateKeyframeProperty evaluates prop across tracks at clip-local tMs, reporting whether an active track was found.
func EvaluateKeyframeProperty(tracks []KeyframeTrack, prop KeyframeProperty, tMs int64, fallback float64) (float64, bool) {
	for _, tr := range tracks {
		if tr.Property == prop && len(tr.Points) > 0 {
			return EvaluateKeyframeTrack(tr, tMs, fallback), true
		}
	}
	return fallback, false
}

// NormalizeAndValidateKeyframes validates property bounds, easings, finiteness, and point limits,
// merges duplicate property tracks, clamps timestamps into [0, durMs], deduplicates equal timestamps
// (last write wins), drops empty tracks, and sorts tracks canonically by Property.
func NormalizeAndValidateKeyframes(tracks []KeyframeTrack, clipKind ClipKind, durMs int64) ([]KeyframeTrack, error) {
	if !clipKind.Valid() {
		return nil, apperr.Validation(fmt.Sprintf("unsupported clip kind %q", clipKind)).
			WithMsg("errors.editor.invalid_document", nil)
	}
	if durMs < 0 {
		return nil, apperr.Validation("clip duration_ms must be >= 0").
			WithMsg("errors.editor.invalid_document", nil)
	}
	if len(tracks) == 0 {
		return nil, nil
	}

	byProp := make(map[KeyframeProperty][]KeyframePoint, len(tracks))
	for _, rawTrack := range tracks {
		prop := KeyframeProperty(strings.TrimSpace(string(rawTrack.Property)))
		if !prop.Valid() {
			return nil, apperr.Validation(fmt.Sprintf("unsupported keyframe property %q", prop)).
				WithMsg("errors.editor.invalid_document", nil)
		}
		minVal, maxVal, allowed := keyframeBounds(clipKind, prop)
		if !allowed {
			return nil, apperr.Validation(fmt.Sprintf("keyframe property %q is not allowed on %q clip", prop, clipKind)).
				WithMsg("errors.editor.invalid_document", nil)
		}
		for _, rawPt := range rawTrack.Points {
			easing := KeyframeEasing(strings.TrimSpace(string(rawPt.Easing)))
			if easing != "" && !easing.Valid() {
				return nil, apperr.Validation(fmt.Sprintf("unsupported keyframe easing %q", easing)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			if math.IsNaN(rawPt.Value) || math.IsInf(rawPt.Value, 0) || rawPt.Value < minVal || rawPt.Value > maxVal {
				return nil, apperr.Validation(fmt.Sprintf("keyframe %q value must be finite and in [%g, %g]", prop, minVal, maxVal)).
					WithMsg("errors.editor.invalid_document", nil)
			}
			tMs := rawPt.TimeMs
			if tMs < 0 {
				tMs = 0
			} else if tMs > durMs {
				tMs = durMs
			}
			byProp[prop] = append(byProp[prop], KeyframePoint{
				TimeMs: tMs,
				Value:  rawPt.Value,
				Easing: easing,
			})
		}
	}

	var out []KeyframeTrack
	for prop, pts := range byProp {
		if len(pts) == 0 {
			continue
		}
		slices.SortStableFunc(pts, func(a, b KeyframePoint) int {
			return cmp.Compare(a.TimeMs, b.TimeMs)
		})
		deduped := dedupKeyframePoints(pts)
		if len(deduped) > MaxKeyframesPerProperty {
			return nil, apperr.Validation(fmt.Sprintf("keyframe property %q exceeds maximum %d points", prop, MaxKeyframesPerProperty)).
				WithMsg("errors.editor.invalid_document", nil)
		}
		out = append(out, KeyframeTrack{
			Property: prop,
			Points:   deduped,
		})
	}
	if len(out) == 0 {
		return nil, nil
	}
	slices.SortFunc(out, func(a, b KeyframeTrack) int {
		return cmp.Compare(a.Property, b.Property)
	})
	return out, nil
}

// CloneKeyframeTracks deep-copies a slice of KeyframeTrack and each track's Points slice.
func CloneKeyframeTracks(tracks []KeyframeTrack) []KeyframeTrack {
	if tracks == nil {
		return nil
	}
	out := make([]KeyframeTrack, len(tracks))
	for i, tr := range tracks {
		out[i] = KeyframeTrack{
			Property: tr.Property,
			Points:   slices.Clone(tr.Points),
		}
	}
	return out
}

// SliceKeyframesForSplit splits clip-local keyframes at splitOffsetMs, inserting exact boundary
// points when splitOffsetMs straddles existing points so curve continuity is preserved on both halves.
func SliceKeyframesForSplit(tracks []KeyframeTrack, splitOffsetMs int64) (left, right []KeyframeTrack) {
	if len(tracks) == 0 {
		return nil, nil
	}
	for _, tr := range tracks {
		pts := prepareSortedKeyframePoints(tr.Points)
		if len(pts) == 0 {
			continue
		}
		var leftPts []KeyframePoint
		var rightPts []KeyframePoint
		hasExact := false
		for _, pt := range pts {
			if pt.TimeMs == splitOffsetMs {
				hasExact = true
			}
			if pt.TimeMs <= splitOffsetMs {
				leftPts = append(leftPts, pt)
			}
			if pt.TimeMs >= splitOffsetMs {
				shifted := pt
				shifted.TimeMs -= splitOffsetMs
				rightPts = append(rightPts, shifted)
			}
		}
		if !hasExact && splitOffsetMs > pts[0].TimeMs && splitOffsetMs < pts[len(pts)-1].TimeMs {
			val, segEasing := evalKeyframeSegmentAt(pts, splitOffsetMs)
			leftPts = append(leftPts, KeyframePoint{
				TimeMs: splitOffsetMs,
				Value:  val,
				Easing: segEasing,
			})
			rightPts = append([]KeyframePoint{{
				TimeMs: 0,
				Value:  val,
				Easing: segEasing,
			}}, rightPts...)
		}
		if len(leftPts) > 0 {
			left = append(left, KeyframeTrack{Property: tr.Property, Points: leftPts})
		}
		if len(rightPts) > 0 {
			right = append(right, KeyframeTrack{Property: tr.Property, Points: rightPts})
		}
	}
	return left, right
}

// ShiftKeyframesForTrim keeps keyframes inside old-clip window [headDeltaMs, headDeltaMs+newDurMs],
// inserts exact straddling boundary points at 0 and newDurMs, shifts timestamps by -headDeltaMs,
// and drops empty tracks.
func ShiftKeyframesForTrim(tracks []KeyframeTrack, headDeltaMs, newDurMs int64) []KeyframeTrack {
	if len(tracks) == 0 || newDurMs < 0 {
		return nil
	}
	winStart := headDeltaMs
	winEnd := headDeltaMs + newDurMs
	var out []KeyframeTrack

	for _, tr := range tracks {
		pts := prepareSortedKeyframePoints(tr.Points)
		if len(pts) == 0 {
			continue
		}
		var kept []KeyframePoint
		hasWinStart := false
		hasWinEnd := false
		for _, pt := range pts {
			if pt.TimeMs == winStart {
				hasWinStart = true
			}
			if pt.TimeMs == winEnd {
				hasWinEnd = true
			}
			if pt.TimeMs >= winStart && pt.TimeMs <= winEnd {
				shifted := pt
				shifted.TimeMs -= headDeltaMs
				kept = append(kept, shifted)
			}
		}
		if !hasWinStart && winStart > pts[0].TimeMs && winStart < pts[len(pts)-1].TimeMs {
			val, segEasing := evalKeyframeSegmentAt(pts, winStart)
			kept = append(kept, KeyframePoint{
				TimeMs: 0,
				Value:  val,
				Easing: segEasing,
			})
		}
		if winEnd > winStart && !hasWinEnd && winEnd > pts[0].TimeMs && winEnd < pts[len(pts)-1].TimeMs {
			val, segEasing := evalKeyframeSegmentAt(pts, winEnd)
			kept = append(kept, KeyframePoint{
				TimeMs: newDurMs,
				Value:  val,
				Easing: segEasing,
			})
		}
		if len(kept) == 0 {
			continue
		}
		slices.SortStableFunc(kept, func(a, b KeyframePoint) int {
			return cmp.Compare(a.TimeMs, b.TimeMs)
		})
		kept = dedupKeyframePoints(kept)
		out = append(out, KeyframeTrack{
			Property: tr.Property,
			Points:   kept,
		})
	}
	return out
}
