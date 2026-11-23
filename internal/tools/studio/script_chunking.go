package studio

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	domainstudio "app/internal/domain/studio"
	"app/internal/progress"
)

// splitRawScriptChunks splits raw script text into chunks of at most maxChars Unicode runes.
// Short inputs (or maxChars <= 0) return a single-element slice containing raw unchanged.
// Multi-chunk splits prefer natural boundaries in priority order: scene/act headers, blank lines,
// newlines, sentence endings/whitespace, and finally a UTF-8 safe rune boundary.
func splitRawScriptChunks(raw string, maxChars int) []string {
	if maxChars <= 0 || utf8.RuneCountInString(raw) <= maxChars {
		return []string{raw}
	}

	runeOffsets := make([]int, 0, utf8.RuneCountInString(raw)+1)
	for i := range raw {
		runeOffsets = append(runeOffsets, i)
	}
	runeOffsets = append(runeOffsets, len(raw))
	total := len(runeOffsets) - 1

	chunks := make([]string, 0, (total+maxChars-1)/maxChars)
	for start := 0; start < total; {
		if total-start <= maxChars {
			chunks = append(chunks, raw[runeOffsets[start]:runeOffsets[total]])
			break
		}
		limit := start + maxChars
		split := findBestRawSplit(raw, runeOffsets, start, limit, total)
		chunks = append(chunks, raw[runeOffsets[start]:runeOffsets[split]])
		start = split
	}
	return chunks
}

func findBestRawSplit(raw string, runeOffsets []int, start, limit, total int) int {
	hasContent := func(end int) bool {
		return end > start && strings.TrimSpace(raw[runeOffsets[start]:runeOffsets[end]]) != ""
	}
	runeAt := func(idx int) rune {
		r, _ := utf8.DecodeRuneInString(raw[runeOffsets[idx]:runeOffsets[idx+1]])
		return r
	}

	// 1. Scene or act header boundary (split immediately before the header line).
	for i := limit; i > start; i-- {
		if runeAt(i-1) != '\n' {
			continue
		}
		lineEndByte := runeOffsets[total]
		if nl := strings.IndexByte(raw[runeOffsets[i]:], '\n'); nl >= 0 {
			lineEndByte = runeOffsets[i] + nl
		}
		if isSceneOrActHeader(raw[runeOffsets[i]:lineEndByte]) && hasContent(i) {
			return i
		}
	}

	// 2. Blank line boundary (\n\n, \r\n\r\n, or whitespace-only line).
	for i := limit - 1; i >= start; i-- {
		if runeAt(i) != '\n' {
			continue
		}
		j := i + 1
		for j < total {
			r := runeAt(j)
			if r == ' ' || r == '\t' || r == '\r' {
				j++
				continue
			}
			break
		}
		if j < total && runeAt(j) == '\n' {
			sepEnd := j + 1
			for sepEnd < total && runeAt(sepEnd) == '\n' {
				sepEnd++
			}
			if sepEnd <= limit && hasContent(sepEnd) {
				return sepEnd
			}
			if hasContent(i + 1) {
				return i + 1
			}
		}
	}

	// 3. Single newline boundary.
	for i := limit - 1; i >= start; i-- {
		if runeAt(i) == '\n' && hasContent(i+1) {
			return i + 1
		}
	}

	// 4a. Sentence punctuation boundary.
	for i := limit - 1; i >= start; i-- {
		r := runeAt(i)
		switch r {
		case '。', '！', '？':
			if hasContent(i + 1) {
				return i + 1
			}
		case '.', '!', '?', ';', '…':
			if i+1 < total && unicode.IsSpace(runeAt(i+1)) {
				if i+2 <= limit && hasContent(i+2) {
					return i + 2
				}
				if hasContent(i + 1) {
					return i + 1
				}
			}
		}
	}

	// 4b. Whitespace boundary.
	for i := limit - 1; i >= start; i-- {
		if unicode.IsSpace(runeAt(i)) && hasContent(i+1) {
			return i + 1
		}
	}

	// 5. Exact UTF-8 rune boundary fallback.
	return limit
}

func isSceneOrActHeader(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "#") {
		hashes := 0
		for hashes < len(trimmed) && trimmed[hashes] == '#' {
			hashes++
		}
		if hashes >= 1 && hashes <= 6 && hashes < len(trimmed) && (trimmed[hashes] == ' ' || trimmed[hashes] == '\t') {
			return true
		}
	}

	upper := strings.ToUpper(trimmed)
	for _, p := range []string{"INT.", "EXT.", "INT/", "EXT/", "I/E.", "INT -", "EXT -"} {
		if strings.HasPrefix(upper, p) {
			return true
		}
	}
	for _, kw := range []string{"SCENE", "CANH", "CẢNH", "ACT"} {
		if hasHeaderKeywordPrefix(trimmed, upper, kw) {
			return true
		}
	}
	return false
}

func hasHeaderKeywordPrefix(trimmed, upper, kw string) bool {
	if !strings.HasPrefix(upper, kw) {
		return false
	}
	kwRunes := utf8.RuneCountInString(kw)
	byteOff := 0
	for count := 0; count < kwRunes && byteOff < len(trimmed); count++ {
		_, sz := utf8.DecodeRuneInString(trimmed[byteOff:])
		byteOff += sz
	}
	rest := trimmed[byteOff:]
	if rest == "" {
		return true
	}
	r, sz := utf8.DecodeRuneInString(rest)
	switch {
	case r == ':' || r == '.' || r == '-' || r == '#' || unicode.IsDigit(r):
		return true
	case r == ' ' || r == '\t':
		after := strings.TrimLeft(rest[sz:], " \t")
		if after == "" {
			return true
		}
		r2, _ := utf8.DecodeRuneInString(after)
		return unicode.IsDigit(r2) || unicode.IsUpper(r2) || r2 == ':' || r2 == '-' || r2 == '#'
	default:
		return false
	}
}

// chunkNormalizedScenesByScenes splits scenes into slices of at most maxScenes scenes for extract_assets.
// When maxScenes <= 0 or len(scenes) <= maxScenes (including empty scenes), a single chunk is returned.
func chunkNormalizedScenesByScenes(scenes []domainstudio.Scene, maxScenes int) [][]domainstudio.Scene {
	if maxScenes <= 0 || len(scenes) <= maxScenes {
		return [][]domainstudio.Scene{scenes}
	}
	chunks := make([][]domainstudio.Scene, 0, (len(scenes)+maxScenes-1)/maxScenes)
	for start := 0; start < len(scenes); start += maxScenes {
		end := min(start+maxScenes, len(scenes))
		chunks = append(chunks, scenes[start:end])
	}
	return chunks
}

// chunkNormalizedScenesByBeats groups consecutive scenes into chunks containing at most maxBeats beats
// for author_shot_prompts. If a single scene has more than maxBeats beats, its Beats are split across
// chunks while preserving the scene header fields (Code, Title, Location, TimeOfDay, Summary).
// When len(scenes) == 0 or maxBeats <= 0, a single chunk containing scenes is returned.
func chunkNormalizedScenesByBeats(scenes []domainstudio.Scene, maxBeats int) [][]domainstudio.Scene {
	if maxBeats <= 0 || len(scenes) == 0 {
		return [][]domainstudio.Scene{scenes}
	}

	var chunks [][]domainstudio.Scene
	var current []domainstudio.Scene
	currentBeats := 0

	flush := func() {
		if len(current) > 0 {
			chunks = append(chunks, current)
			current = nil
			currentBeats = 0
		}
	}

	for _, sc := range scenes {
		n := len(sc.Beats)
		if n > maxBeats {
			flush()
			for start := 0; start < n; start += maxBeats {
				end := min(start+maxBeats, n)
				part := domainstudio.Scene{
					Code:      sc.Code,
					Title:     sc.Title,
					Location:  sc.Location,
					TimeOfDay: sc.TimeOfDay,
					Summary:   sc.Summary,
					Beats:     slices.Clone(sc.Beats[start:end]),
				}
				if end-start == maxBeats {
					chunks = append(chunks, []domainstudio.Scene{part})
				} else {
					current = []domainstudio.Scene{part}
					currentBeats = end - start
				}
			}
			continue
		}

		if len(current) > 0 && currentBeats+n > maxBeats {
			flush()
		}
		scCopy := sc
		scCopy.Beats = slices.Clone(sc.Beats)
		current = append(current, scCopy)
		currentBeats += n
	}
	flush()

	if len(chunks) == 0 {
		return [][]domainstudio.Scene{scenes}
	}
	return chunks
}

func truncateRunes(s string, maxRunes int) string {
	clean := strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(clean) <= maxRunes {
		return clean
	}
	n := 0
	for i := range clean {
		if n == maxRunes {
			return clean[:i] + "…"
		}
		n++
	}
	return clean
}

func reportChunkProgress(ctx context.Context, chunkIdx, totalChunks int, key, baseMsg string) {
	if totalChunks <= 1 {
		return
	}
	pct := 15.0 + (75.0 * float64(chunkIdx) / float64(totalChunks))
	progress.Report(ctx, progress.Update{
		Percent: pct,
		Message: fmt.Sprintf("%s (chunk %d/%d)…", baseMsg, chunkIdx+1, totalChunks),
		Key:     key,
		Params: map[string]string{
			"current": strconv.Itoa(chunkIdx + 1),
			"total":   strconv.Itoa(totalChunks),
		},
	})
}
