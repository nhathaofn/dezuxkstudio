package editor

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/apperr"
	domainbinaries "app/internal/domain/binaries"
	"app/internal/engine"
	"app/internal/security"
	"app/internal/tools/mediautil"
)

func TestDownsampleF32Peaks_Normalized(t *testing.T) {
	samples := []float32{0.0, -0.5, 0.25, -1.0, 0.1, 0.8}
	buf := make([]byte, len(samples)*4)
	for i, v := range samples {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	peaks := downsampleF32Peaks(buf, 3)
	if len(peaks) != 3 {
		t.Fatalf("expected 3 buckets, got %d", len(peaks))
	}
	if peaks[0] != 0.5 || peaks[1] != 1.0 || peaks[2] != 0.8 {
		t.Fatalf("unexpected peaks: %+v", peaks)
	}
}

func TestNeedsProxyOrRemux(t *testing.T) {
	// Native MP4 H.264 + AAC -> zero proxy.
	if needsProxyOrRemux(".mp4", mediautil.FFprobeResult{Probed: true, VideoCodec: "h264", HasAudio: true, AudioCodec: "aac"}) {
		t.Fatalf("expected H.264+AAC MP4 not to require proxy")
	}
	// MKV / MXF / MOV -> remux or proxy.
	for _, ext := range []string{".mkv", ".mxf", ".mov", ".ts"} {
		if !needsProxyOrRemux(ext, mediautil.FFprobeResult{Probed: true, VideoCodec: "h264", HasAudio: true, AudioCodec: "aac"}) {
			t.Fatalf("expected %s to require remux/proxy", ext)
		}
	}
	// MP4 HEVC -> proxy.
	if !needsProxyOrRemux(".mp4", mediautil.FFprobeResult{Probed: true, VideoCodec: "hevc"}) {
		t.Fatalf("expected HEVC MP4 to require proxy")
	}
}

func TestSignAndResolveCacheFile(t *testing.T) {
	tmp := t.TempDir()
	signer := security.NewTicketSigner([]byte("01234567890123456789012345678901"))
	svc := newTestEditorService(t, tmp, signer, nil, nil)
	defer svc.Close()

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Cache Demo"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	wavePath := filepath.Join(snap.Record.RootDir, "cache", "waveforms", "abc123.peaks.json")
	if err := os.WriteFile(wavePath, []byte(`{"peaks":[0.2,0.5]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	signedURL, err := svc.SignCacheURL(snap.Record.ID, CacheWaveforms, "abc123.peaks.json")
	if err != nil {
		t.Fatalf("SignCacheURL: %v", err)
	}
	if signedURL == "" {
		t.Fatal("expected non-empty signed cache URL")
	}

	// Extract ticket param cleanly.
	const marker = "&ticket="
	idx := -1
	for i := 0; i+len(marker) <= len(signedURL); i++ {
		if signedURL[i:i+len(marker)] == marker {
			idx = i + len(marker)
			break
		}
	}
	if idx < 0 {
		t.Fatalf("missing ticket in signed URL: %s", signedURL)
	}
	ticket := signedURL[idx:]

	resolved, mime, err := svc.ResolveCacheFile(context.Background(), snap.Record.ID, "waveforms", "abc123.peaks.json", ticket)
	if err != nil {
		t.Fatalf("ResolveCacheFile valid ticket failed: %v", err)
	}
	if resolved != wavePath || mime != "application/json; charset=utf-8" {
		t.Fatalf("unexpected resolve result: path=%q mime=%q", resolved, mime)
	}

	// Wrong file / traversal must fail.
	if _, _, err := svc.ResolveCacheFile(context.Background(), snap.Record.ID, "waveforms", "../project.json", ticket); err == nil {
		t.Fatal("expected path traversal rejection")
	}
	if _, _, err := svc.ResolveCacheFile(context.Background(), snap.Record.ID, "waveforms", "other.peaks.json", ticket); !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected Unauthorized for mismatched asset ticket, got %v", err)
	}
}

func TestSignCacheURL_And_ResolveCacheFile_SecurityAndValidation(t *testing.T) {
	tmp := t.TempDir()
	signer := security.NewTicketSigner([]byte("01234567890123456789012345678901"))
	svc := newTestEditorService(t, tmp, signer, nil, nil)
	defer svc.Close()

	snap, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Cache Sec"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// SignCacheURL must reject empty projectID, ':' or '..' in projectID, and '..' filenames.
	for _, tc := range []struct {
		pid  string
		kind CacheKind
		file string
	}{
		{"", CacheWaveforms, "a.peaks.json"},
		{"proj:colon", CacheWaveforms, "a.peaks.json"},
		{"proj..dot", CacheWaveforms, "a.peaks.json"},
		{snap.Record.ID, CacheWaveforms, "../secret.peaks.json"},
		{snap.Record.ID, CacheWaveforms, "a..b.peaks.json"},
		{snap.Record.ID, CacheWaveforms, "wrong.json"},
		{snap.Record.ID, CacheLUTs, "wrong.txt"},
		{snap.Record.ID, CacheFilmstrips, "wrong.png"},
		{snap.Record.ID, CacheProxies, "wrong.mov"},
		{snap.Record.ID, CacheAnalysis, "wrong.cube"},
	} {
		if _, err := svc.SignCacheURL(tc.pid, tc.kind, tc.file); !apperr.IsCode(err, apperr.CodeValidation) {
			t.Fatalf("SignCacheURL(%q, %q, %q) expected CodeValidation, got %v", tc.pid, tc.kind, tc.file, err)
		}
	}

	// SignProjectCacheURL also rejects bad refs and checks project existence.
	if _, err := svc.SignProjectCacheURL(context.Background(), "missing-proj", CacheWaveforms, "a.peaks.json"); !apperr.IsCode(err, apperr.CodeNotFound) {
		t.Fatalf("SignProjectCacheURL missing project expected CodeNotFound, got %v", err)
	}

	// Helper to mint a valid raw ticket directly (bypassing SignCacheURL validation)
	// so ResolveCacheFile's own extension/regular-file/symlink/FileGuard checks are tested directly.
	signRaw := func(kind CacheKind, fileName string) string {
		t.Helper()
		tk, sErr := signer.SignTicket(cacheAssetKey(snap.Record.ID, kind, fileName), security.PurposeEditorCache, time.Minute)
		if sErr != nil {
			t.Fatal(sErr)
		}
		return tk
	}

	// Per-kind extension allowlist enforcement on ResolveCacheFile.
	badWave := filepath.Join(snap.Record.RootDir, "cache", "waveforms", "bad.json")
	if err := os.WriteFile(badWave, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.ResolveCacheFile(context.Background(), snap.Record.ID, string(CacheWaveforms), "bad.json", signRaw(CacheWaveforms, "bad.json")); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected extension rejection for waveforms bad.json, got %v", err)
	}

	// Non-regular file (directory named as .peaks.json) must be rejected.
	dirTarget := filepath.Join(snap.Record.RootDir, "cache", "waveforms", "subdir.peaks.json")
	if err := os.MkdirAll(dirTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.ResolveCacheFile(context.Background(), snap.Record.ID, string(CacheWaveforms), "subdir.peaks.json", signRaw(CacheWaveforms, "subdir.peaks.json")); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected non-regular file rejection for directory target, got %v", err)
	}

	// Valid files for all remaining cache kinds resolve cleanly, and FileGuard runs on realTarget.
	validFiles := []struct {
		kind CacheKind
		name string
		mime string
	}{
		{CacheAnalysis, "beats.json", "application/json; charset=utf-8"},
		{CacheLUTs, "look.cube", "text/plain; charset=utf-8"},
		{CacheFilmstrips, "strip.jpg", "image/jpeg"},
		{CacheProxies, "proxy.mp4", "video/mp4"},
	}
	for _, vf := range validFiles {
		dir := filepath.Join(snap.Record.RootDir, "cache", string(vf.kind))
		_ = os.MkdirAll(dir, 0o755)
		full := filepath.Join(dir, vf.name)
		if err := os.WriteFile(full, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
		urlStr, err := svc.SignProjectCacheURL(context.Background(), snap.Record.ID, vf.kind, vf.name)
		if err != nil {
			t.Fatalf("SignProjectCacheURL(%s): %v", vf.kind, err)
		}
		if !strings.Contains(urlStr, "&ticket=") {
			t.Fatalf("missing ticket in %q", urlStr)
		}
		gotPath, gotMIME, err := svc.ResolveCacheFile(context.Background(), snap.Record.ID, string(vf.kind), vf.name, signRaw(vf.kind, vf.name))
		if err != nil || gotMIME != vf.mime || gotPath == "" {
			t.Fatalf("ResolveCacheFile(%s) failed: path=%q mime=%q err=%v", vf.kind, gotPath, gotMIME, err)
		}

		var checkedTarget string
		guarded := engine.WithFileGuard(context.Background(), func(p string, write bool) error {
			checkedTarget = p
			if write {
				t.Fatalf("ResolveCacheFile must pass write=false to FileGuard")
			}
			return apperr.New(apperr.CodeUnauthorized, "denied")
		})
		if _, _, err := svc.ResolveCacheFile(guarded, snap.Record.ID, string(vf.kind), vf.name, signRaw(vf.kind, vf.name)); !apperr.IsCode(err, apperr.CodeUnauthorized) {
			t.Fatalf("expected FileGuard rejection on ResolveCacheFile, got %v", err)
		}
		if checkedTarget != gotPath {
			t.Fatalf("expected FileGuard to receive resolved realTarget %q, got %q", gotPath, checkedTarget)
		}
	}

	// Symlink escape inside cache dir pointing outside project root must be blocked.
	outsideFile := filepath.Join(tmp, "outside_secret.peaks.json")
	if err := os.WriteFile(outsideFile, []byte(`{"peaks":[1]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkPath := filepath.Join(snap.Record.RootDir, "cache", "waveforms", "escape.peaks.json")
	if err := os.Symlink(outsideFile, symlinkPath); err != nil {
		// On Windows without SeCreateSymbolicLinkPrivilege, verify at least EvalSymlinks-aware directory escape isn't silently hidden unless OS blocks symlink creation.
		t.Logf("os.Symlink unavailable on host (%v); skipping symlink escape subcheck", err)
	} else {
		_, _, rErr := svc.ResolveCacheFile(context.Background(), snap.Record.ID, string(CacheWaveforms), "escape.peaks.json", signRaw(CacheWaveforms, "escape.peaks.json"))
		if !apperr.IsCode(rErr, apperr.CodeUnauthorized) {
			t.Fatalf("expected CodeUnauthorized for cache symlink escape, got %v", rErr)
		}
	}
}

func TestDownsampleF32Peaks_NaNInfClampAndEmptyInputs(t *testing.T) {
	if got := downsampleF32Peaks(nil, 4); len(got) != 0 {
		t.Fatalf("expected empty peaks for empty input, got %+v", got)
	}
	if got := downsampleF32Peaks([]byte{1, 2}, 4); len(got) != 0 {
		t.Fatalf("expected empty peaks for <4 byte input, got %+v", got)
	}
	if got := downsampleF32Peaks(make([]byte, 16), 0); len(got) != 1 || got[0] != 0 {
		t.Fatalf("expected single zero bucket for buckets <= 0, got %+v", got)
	}

	samples := []float32{
		float32(math.NaN()),
		float32(math.Inf(1)),
		float32(math.Inf(-1)),
		-0.75,
		0.25,
		2.5,
	}
	buf := make([]byte, len(samples)*4)
	for i, s := range samples {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(s))
	}
	peaks := downsampleF32Peaks(buf, 3)
	if len(peaks) != 3 {
		t.Fatalf("expected 3 buckets, got %d", len(peaks))
	}
	for i, pk := range peaks {
		if math.IsNaN(pk) || math.IsInf(pk, 0) || pk < 0 || pk > 1 {
			t.Fatalf("bucket %d out of finite [0,1] bounds: %v", i, pk)
		}
	}
	if peaks[0] != 0 || peaks[1] != 0.3 || peaks[2] != 1.0 {
		t.Fatalf("expected [0, 0.3, 1.0] for normalized NaN/Inf/2.5 input, got %+v", peaks)
	}
}

func TestResolveCacheFile_AllKindsExpiredAndCrossProject(t *testing.T) {
	tmp := t.TempDir()
	secret := []byte("01234567890123456789012345678901")
	signer := security.NewTicketSigner(secret)
	svc := newTestEditorService(t, tmp, signer, nil, nil)
	defer svc.Close()

	projA, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Proj A"})
	if err != nil {
		t.Fatal(err)
	}
	projB, err := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Proj B"})
	if err != nil {
		t.Fatal(err)
	}

	// All 5 CacheKinds resolve via SignCacheURL -> ResolveCacheFile.
	kinds := []struct {
		kind CacheKind
		file string
		mime string
	}{
		{CacheWaveforms, "w1.peaks.json", "application/json; charset=utf-8"},
		{CacheFilmstrips, "f1_4x1_strip.jpg", "image/jpeg"},
		{CacheProxies, "p1_preview.mp4", "video/mp4"},
		{CacheAnalysis, "a1_beats.json", "application/json; charset=utf-8"},
		{CacheLUTs, "look1.cube", "text/plain; charset=utf-8"},
	}
	for _, k := range kinds {
		p := filepath.Join(projA.Record.RootDir, "cache", string(k.kind), k.file)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
		signed, err := svc.SignCacheURL(projA.Record.ID, k.kind, k.file)
		if err != nil {
			t.Fatalf("SignCacheURL(%s): %v", k.kind, err)
		}
		idx := strings.LastIndex(signed, "&ticket=")
		if idx < 0 {
			t.Fatalf("missing ticket in %q", signed)
		}
		tk := signed[idx+len("&ticket="):]
		gotPath, gotMIME, err := svc.ResolveCacheFile(context.Background(), projA.Record.ID, string(k.kind), k.file, tk)
		if err != nil || gotPath != p || gotMIME != k.mime {
			t.Fatalf("ResolveCacheFile(%s) got path=%q mime=%q err=%v", k.kind, gotPath, gotMIME, err)
		}
		// Cross-project ticket replay rejected even when Proj B has same filename.
		pbFile := filepath.Join(projB.Record.RootDir, "cache", string(k.kind), k.file)
		_ = os.MkdirAll(filepath.Dir(pbFile), 0o755)
		_ = os.WriteFile(pbFile, []byte("other"), 0o644)
		if _, _, err := svc.ResolveCacheFile(context.Background(), projB.Record.ID, string(k.kind), k.file, tk); !apperr.IsCode(err, apperr.CodeUnauthorized) {
			t.Fatalf("expected cross-project replay rejection for %s, got %v", k.kind, err)
		}
	}

	// Deterministic expired ticket (ExpiresAt in the past, valid HMAC signature) -> CodeUnauthorized.
	expClaims := security.TicketClaims{
		AssetID:   cacheAssetKey(projA.Record.ID, CacheWaveforms, "w1.peaks.json"),
		Purpose:   security.PurposeEditorCache,
		ExpiresAt: time.Now().Unix() - 10,
		Nonce:     "expired-nonce-01",
	}
	rawExp, _ := json.Marshal(expClaims)
	payloadPart := base64.RawURLEncoding.EncodeToString(rawExp)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payloadPart))
	expTicket := payloadPart + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if _, _, err := svc.ResolveCacheFile(context.Background(), projA.Record.ID, string(CacheWaveforms), "w1.peaks.json", expTicket); !apperr.IsCode(err, apperr.CodeUnauthorized) {
		t.Fatalf("expected CodeUnauthorized for expired cache ticket, got %v", err)
	}
	if _, _, err := svc.ResolveCacheFile(context.Background(), projA.Record.ID, "bogus", "w1.peaks.json", expTicket); !apperr.IsCode(err, apperr.CodeValidation) {
		t.Fatalf("expected CodeValidation for invalid cache kind, got %v", err)
	}
}

func TestMediaCachePool_WorkersGenerateWaveformFilmstripProxyAndEmit(t *testing.T) {
	tmp := t.TempDir()
	// Build float32 PCM sample fixture containing NaN, -0.5, 0.75, 0.25.
	waveSamples := []float32{float32(math.NaN()), -0.5, 0.75, 0.25}
	waveBuf := make([]byte, len(waveSamples)*4)
	for i, s := range waveSamples {
		binary.LittleEndian.PutUint32(waveBuf[i*4:], math.Float32bits(s))
	}
	ffmpegExe, ffprobeExe, _ := writeFakeCacheAndFrameTools(t, filepath.Join(tmp, "tools"), waveBuf)

	cacheCh := make(chan MediaCacheReadyNotice, 4)
	emitter := &concurrentEmitter{cacheCh: cacheCh}
	signer := security.NewTicketSigner([]byte("01234567890123456789012345678901"))
	svc := newTestEditorService(t, tmp, signer, nil, emitter)
	defer svc.Close()
	svc.binaries = &stubBinaries{
		paths: map[domainbinaries.BinaryID]string{
			domainbinaries.IDFFmpeg:  ffmpegExe,
			domainbinaries.IDFFprobe: ffprobeExe,
		},
	}

	// MKV + HEVC from fake ffprobe guarantees ensureWaveformCache, ensureFilmstripCache, AND ensureProxyCache run.
	vidPath := filepath.Join(tmp, "camera.mkv")
	if err := os.WriteFile(vidPath, []byte("mkv-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	snap, added, err := svc.ImportMedia(context.Background(), ImportMediaParams{
		ProjectID: func() string {
			s, cErr := svc.CreateProject(context.Background(), CreateProjectParams{Title: "Worker Pool"})
			if cErr != nil {
				t.Fatal(cErr)
			}
			return s.Record.ID
		}(),
		Paths: []string{vidPath},
	})
	if err != nil || len(added) != 1 {
		t.Fatalf("ImportMedia failed: err=%v added=%d", err, len(added))
	}
	revAfterImport := snap.Document.Revision

	var ready MediaCacheReadyNotice
	select {
	case ready = <-cacheCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for mediaCachePool EmitMediaCacheReady")
	}

	if ready.ProjectID != snap.Record.ID || ready.MediaID != added[0].ID {
		t.Fatalf("unexpected cache notice target: %+v", ready)
	}
	if ready.Item.WaveformPath == "" || ready.Item.FilmstripPath == "" || ready.Item.ProxyPath == "" {
		t.Fatalf("expected waveform, filmstrip, and proxy cache paths populated, got %+v", ready.Item)
	}
	if ready.Item.FilmstripCols <= 0 || ready.Item.FilmstripRows <= 0 || ready.Item.FilmstripFrameW <= 0 {
		t.Fatalf("expected filmstrip dimensions populated, got %+v", ready.Item)
	}
	if ready.Item.FilmstripCols*ready.Item.FilmstripRows < 12 {
		t.Fatalf("expected high-density filmstrip >= 12 frames for 4s video, got %dx%d", ready.Item.FilmstripCols, ready.Item.FilmstripRows)
	}
	if !strings.HasSuffix(ready.Item.FilmstripPath, "_v2_strip.jpg") {
		t.Fatalf("expected versioned _v2_strip.jpg filmstrip filename, got %q", ready.Item.FilmstripPath)
	}
	if ready.CacheURLs.WaveformURL == "" || ready.CacheURLs.FilmstripURL == "" || ready.CacheURLs.ProxyURL == "" {
		t.Fatalf("expected signed URLs populated in notice, got %+v", ready.CacheURLs)
	}
	// Verify waveform JSON peaks are finite and non-NaN even when source PCM had NaN.
	waveDisk, err := os.ReadFile(filepath.Join(snap.Record.RootDir, "cache", string(CacheWaveforms), ready.Item.WaveformPath))
	if err != nil {
		t.Fatalf("read generated waveform json: %v", err)
	}
	var wf waveformFile
	if err := json.Unmarshal(waveDisk, &wf); err != nil || len(wf.Peaks) == 0 {
		t.Fatalf("invalid generated waveform json: err=%v wf=%+v", err, wf)
	}
	for _, pk := range wf.Peaks {
		if math.IsNaN(pk) || math.IsInf(pk, 0) {
			t.Fatalf("non-finite peak in generated waveform: %+v", wf.Peaks)
		}
	}

	// Verify revision stayed constant when cache worker finished.
	latest, err := svc.GetProject(context.Background(), snap.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if latest.Document.Revision != revAfterImport {
		t.Fatalf("cache worker must not bump project revision: got %d want %d", latest.Document.Revision, revAfterImport)
	}
}

func TestEnsureFilmstripCache_HighDensityAndVersionedFilename(t *testing.T) {
	tmp := t.TempDir()
	ffmpegExe, _, logPath := writeFakeCacheAndFrameTools(t, filepath.Join(tmp, "tools"), nil)
	svc := newTestEditorService(t, tmp, nil, nil, nil)
	defer svc.Close()

	pool := &mediaCachePool{svc: svc}
	projDir := filepath.Join(tmp, "proj")
	srcPath := filepath.Join(tmp, "sample.mp4")
	if err := os.WriteFile(srcPath, []byte("mp4"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Legacy v1 strip file on disk must not prevent generating the new _v2_strip.jpg artifact.
	legacyPath := filepath.Join(projDir, "cache", string(CacheFilmstrips), "h4s_4x1_strip.jpg")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte("old-v1"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		hash      string
		durSec    float64
		wantCols  int
		wantRows  int
		minFrames int
	}{
		{name: "short_under_1s", hash: "h05s", durSec: 0.5, wantCols: 4, wantRows: 1, minFrames: 4},
		{name: "one_second_floor", hash: "h1s", durSec: 1.0, wantCols: 12, wantRows: 1, minFrames: 12},
		{name: "four_seconds", hash: "h4s", durSec: 4.0, wantCols: 12, wantRows: 1, minFrames: 12},
		{name: "ten_seconds_3fps", hash: "h10s", durSec: 10.0, wantCols: 12, wantRows: 3, minFrames: 30},
		{name: "long_video_clamped_96", hash: "h60s", durSec: 60.0, wantCols: 12, wantRows: 8, minFrames: 96},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name, cols, rows, err := pool.ensureFilmstripCache(context.Background(), ffmpegExe, projDir, srcPath, tc.hash, mediautil.FFprobeResult{
				Probed:      true,
				DurationSec: tc.durSec,
			})
			if err != nil {
				t.Fatalf("ensureFilmstripCache failed: %v", err)
			}
			if cols != tc.wantCols || rows != tc.wantRows {
				t.Fatalf("got %dx%d, want %dx%d", cols, rows, tc.wantCols, tc.wantRows)
			}
			if cols*rows < tc.minFrames {
				t.Fatalf("expected >= %d frames, got %d", tc.minFrames, cols*rows)
			}
			if !strings.HasSuffix(name, "_v2_strip.jpg") {
				t.Fatalf("expected _v2_strip.jpg filename, got %q", name)
			}
			outPath := filepath.Join(projDir, "cache", string(CacheFilmstrips), name)
			if _, statErr := os.Stat(outPath); statErr != nil {
				t.Fatalf("expected strip file on disk %q: %v", outPath, statErr)
			}
		})
	}

	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read fake ffmpeg log: %v", err)
	}
	if !strings.Contains(string(logBytes), "tile=12x8") {
		t.Fatalf("expected tile=12x8 invocation in ffmpeg log:\n%s", string(logBytes))
	}
}
