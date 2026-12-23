package editor

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"app/internal/apperr"
	"app/internal/config"
	domaineditor "app/internal/domain/editor"
	"app/internal/engine"
	"app/internal/fsutil"
	"app/internal/runner"
	"app/internal/safego"
	"app/internal/security"
	"app/internal/tools/mediautil"
)

// CacheKind enumerates generated editor cache subdirectories under <project>/cache/.
type CacheKind string

const (
	CacheWaveforms  CacheKind = "waveforms"
	CacheFilmstrips CacheKind = "filmstrips"
	CacheProxies    CacheKind = "proxies"
	CacheAnalysis   CacheKind = "analysis"
	CacheLUTs       CacheKind = "luts"
)

// Valid reports whether k is a supported editor cache kind.
func (k CacheKind) Valid() bool {
	return k == CacheWaveforms || k == CacheFilmstrips || k == CacheProxies || k == CacheAnalysis || k == CacheLUTs
}

// SignedCacheURLs holds short-lived signed HTTP URLs for a single MediaItem's cache artifacts.
type SignedCacheURLs struct {
	WaveformURL   string `json:"waveform_url,omitempty"`
	FilmstripURL  string `json:"filmstrip_url,omitempty"`
	ProxyURL      string `json:"proxy_url,omitempty"`
	BeatsURL      string `json:"beats_url,omitempty"`
	TranscriptURL string `json:"transcript_url,omitempty"`
}

// MediaCacheReadyNotice notifies subscribers that background FFmpeg cache generation finished for one media item.
type MediaCacheReadyNotice struct {
	ProjectID string                 `json:"project_id"`
	MediaID   string                 `json:"media_id"`
	Revision  int                    `json:"revision"`
	Item      domaineditor.MediaItem `json:"item"`
	CacheURLs SignedCacheURLs        `json:"cache_urls"`
}

type waveformFile struct {
	Peaks      []float64 `json:"peaks"`
	SampleRate int       `json:"sample_rate"`
	DurationMs int64     `json:"duration_ms"`
}

type cacheJob struct {
	ProjectID  string
	ProjectDir string
	MediaItem  domaineditor.MediaItem
}

type cacheKey struct{ project, media, path string }

func (j cacheJob) key() cacheKey { return cacheKey{j.ProjectID, j.MediaItem.ID, j.MediaItem.MediaPath} }

type mediaCachePool struct {
	pending map[cacheKey]bool
	mu      sync.Mutex
	active  map[string]*cacheActivity
	svc     *Service
	queue   chan cacheJob
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	once    sync.Once
}

type cacheActivity struct {
	deleting bool
	jobs     map[chan struct{}]context.CancelFunc
}

func (p *mediaCachePool) activity(id string) *cacheActivity {
	if p.active == nil {
		p.active = make(map[string]*cacheActivity)
	}
	if p.active[id] == nil {
		p.active[id] = &cacheActivity{jobs: make(map[chan struct{}]context.CancelFunc)}
	}
	return p.active[id]
}

func (p *mediaCachePool) register(ctx context.Context, id string) (context.Context, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.activity(id)
	if a.deleting {
		return ctx, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	a.jobs[done] = cancel
	return ctx, func() {
		cancel()
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(a.jobs, done)
		close(done)
		if !a.deleting && len(a.jobs) == 0 {
			delete(p.active, id)
		}
	}
}

// Drain before taking the document lock, which a finishing worker may need.
func (p *mediaCachePool) pause(ctx context.Context, id string) (func(), error) {
	p.mu.Lock()
	a := p.activity(id)
	if a.deleting {
		p.mu.Unlock()
		return nil, apperr.Unavailable("project deletion in progress")
	}
	a.deleting = true
	var pending []chan struct{}
	for done, cancel := range a.jobs {
		cancel()
		pending = append(pending, done)
	}
	p.mu.Unlock()
	resume := func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		a.deleting = false
		if len(a.jobs) == 0 {
			delete(p.active, id)
		}
	}
	for _, done := range pending {
		select {
		case <-done:
		case <-ctx.Done():
			resume()
			return nil, ctx.Err()
		}
	}
	return resume, nil
}

func newMediaCachePool(svc *Service) *mediaCachePool {
	ctx, cancel := context.WithCancel(context.Background())
	cfg := svc.editorCfg
	queueCap := cfg.CacheQueueCapacity
	if queueCap <= 0 {
		queueCap = config.Default(config.ModeDesktop).Editor.CacheQueueCapacity
	}
	workers := cfg.CacheWorkers
	if workers <= 0 {
		workers = config.Default(config.ModeDesktop).Editor.CacheWorkers
	}
	p := &mediaCachePool{
		svc:    svc,
		queue:  make(chan cacheJob, queueCap),
		ctx:    ctx,
		cancel: cancel,
	}
	for i := 0; i < workers; i++ {
		p.wg.Add(1)
		safego.Go("editor.cache.worker", func() {
			defer p.wg.Done()
			p.runWorker()
		})
	}
	return p
}

func (p *mediaCachePool) Enqueue(job cacheJob) {
	select {
	case <-p.ctx.Done():
		return
	default:
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending == nil {
		p.pending = make(map[cacheKey]bool)
	}
	if p.pending[job.key()] {
		return
	}
	select {
	case p.queue <- job:
		p.pending[job.key()] = true
	default:
		if p.svc.log != nil {
			p.svc.log.WarnContext(p.ctx, "editor: media cache queue full, dropping background job", "project_id", job.ProjectID, "media_id", job.MediaItem.ID)
		}
	}
}

func (p *mediaCachePool) Close() {
	p.once.Do(func() {
		p.cancel()
		p.wg.Wait()
	})
}

func (p *mediaCachePool) runWorker() {
	for {
		select {
		case <-p.ctx.Done():
			return
		case job := <-p.queue:
			p.processJob(p.ctx, job)
			p.mu.Lock()
			delete(p.pending, job.key())
			p.mu.Unlock()
		}
	}
}

func (p *mediaCachePool) processJob(ctx context.Context, job cacheJob) {
	if job.MediaItem.Kind != domaineditor.ClipVideo && job.MediaItem.Kind != domaineditor.ClipAudio {
		return
	}
	ctx, finish := p.register(ctx, job.ProjectID)
	if finish == nil {
		return
	}
	defer finish()
	rec, err := p.svc.repo.GetProject(ctx, job.ProjectID)
	if err != nil || rec.ID != job.ProjectID || filepath.Clean(rec.RootDir) != filepath.Clean(job.ProjectDir) {
		return
	}
	guardCtx := p.svc.withFileGuard(ctx)
	srcPath, err := p.svc.anchorPath(guardCtx, job.MediaItem.MediaPath)
	if err != nil {
		if p.svc.log != nil {
			p.svc.log.WarnContext(guardCtx, "editor: media cache job rejected invalid path", "project_id", job.ProjectID, "media_id", job.MediaItem.ID, "error", err)
		}
		return
	}
	if err := p.svc.checkFile(guardCtx, srcPath, false); err != nil {
		if p.svc.log != nil {
			p.svc.log.WarnContext(guardCtx, "editor: media cache job blocked by file guard", "project_id", job.ProjectID, "media_id", job.MediaItem.ID, "error", err)
		}
		return
	}
	info, err := os.Stat(srcPath)
	if err != nil {
		return
	}
	hash := computeMediaHash(srcPath, info.Size(), info.ModTime().UnixNano())

	ffmpegExe := p.svc.resolveBinaryOptional(guardCtx, "ffmpeg")
	ffprobeExe := p.svc.resolveBinaryOptional(guardCtx, "ffprobe")

	meta := mediautil.FFprobeResult{
		DurationSec: float64(job.MediaItem.DurationMs) / 1000.0,
		Width:       job.MediaItem.Width,
		Height:      job.MediaItem.Height,
		FPS:         job.MediaItem.FPS,
		HasAudio:    job.MediaItem.HasAudio,
		VideoCodec:  job.MediaItem.VideoCodec,
		AudioCodec:  job.MediaItem.AudioCodec,
	}
	meta.Probed = meta.DurationSec > 0 && ((job.MediaItem.Kind == domaineditor.ClipVideo && meta.VideoCodec != "" && meta.Width > 0 && meta.Height > 0 && (!meta.HasAudio || meta.AudioCodec != "")) || (job.MediaItem.Kind == domaineditor.ClipAudio && meta.AudioCodec != ""))
	if !meta.Probed && ffprobeExe != "" {
		probeCtx, cancel := context.WithTimeout(guardCtx, p.svc.editorCfg.FFprobeTimeout)
		probed, pErr := mediautil.ProbeFile(probeCtx, ffprobeExe, srcPath)
		cancel()
		if pErr == nil {
			meta = probed
		}
	}

	if ffmpegExe == "" {
		return
	}

	waveRel, err := p.ensureWaveformCache(guardCtx, ffmpegExe, job.ProjectDir, srcPath, hash, meta)
	if err != nil && p.svc.log != nil {
		p.svc.log.DebugContext(guardCtx, "editor: waveform cache skipped", "project_id", job.ProjectID, "media_id", job.MediaItem.ID, "error", err)
	}

	var stripRel string
	var stripCols, stripRows int
	if job.MediaItem.Kind == domaineditor.ClipVideo {
		stripRel, stripCols, stripRows, err = p.ensureFilmstripCache(guardCtx, ffmpegExe, job.ProjectDir, srcPath, hash, meta)
		if err != nil && p.svc.log != nil {
			p.svc.log.DebugContext(guardCtx, "editor: filmstrip cache skipped", "project_id", job.ProjectID, "media_id", job.MediaItem.ID, "error", err)
		}
	}

	var proxyRel string
	if job.MediaItem.Kind == domaineditor.ClipVideo && needsProxyOrRemux(filepath.Ext(srcPath), meta) {
		proxyRel, err = p.ensureProxyCache(guardCtx, ffmpegExe, job.ProjectDir, srcPath, hash, meta)
		if err != nil && p.svc.log != nil {
			p.svc.log.WarnContext(guardCtx, "editor: proxy cache failed", "project_id", job.ProjectID, "media_id", job.MediaItem.ID, "error", err)
		}
	}

	if waveRel == "" && stripRel == "" && proxyRel == "" {
		return
	}

	cfg := p.svc.editorCfg
	p.svc.applyMediaCacheResult(guardCtx, job.ProjectID, job.MediaItem.ID, func(item *domaineditor.MediaItem) {
		if meta.Probed {
			if meta.DurationSec > 0 && item.DurationMs <= 0 {
				item.DurationMs = int64(math.Round(meta.DurationSec * 1000.0))
			}
			if meta.Width > 0 {
				item.Width = meta.Width
			}
			if meta.Height > 0 {
				item.Height = meta.Height
			}
			if meta.FPS > 0 {
				item.FPS = meta.FPS
			}
			item.HasAudio = meta.HasAudio
			item.VideoCodec = meta.VideoCodec
			item.AudioCodec = meta.AudioCodec
		}
		if waveRel != "" {
			item.WaveformPath = waveRel
		}
		if stripRel != "" {
			item.FilmstripPath = stripRel
			item.FilmstripCols = stripCols
			item.FilmstripRows = stripRows
			item.FilmstripFrameW = cfg.FilmstripTileWidth
			item.FilmstripFrameH = cfg.FilmstripTileHeight
		}
		if proxyRel != "" {
			item.ProxyPath = proxyRel
		}
	})
}

func (p *mediaCachePool) ensureWaveformCache(ctx context.Context, ffmpegExe, projectDir, srcPath, hash string, meta mediautil.FFprobeResult) (string, error) {
	if !meta.HasAudio && meta.Probed {
		return "", nil
	}
	cfg := p.svc.editorCfg
	fileName := hash + ".peaks.json"
	outAbs := filepath.Join(filepath.Clean(projectDir), "cache", string(CacheWaveforms), fileName)
	if err := engine.CheckFile(ctx, outAbs, true); err != nil {
		return "", err
	}
	if _, err := os.Stat(outAbs); err == nil {
		return fileName, nil
	}
	waveDir := filepath.Dir(outAbs)
	if err := os.MkdirAll(waveDir, 0o755); err != nil {
		return "", err
	}

	tmpRaw, err := os.CreateTemp(waveDir, ".wave-*.f32.tmp")
	if err != nil {
		return "", err
	}
	rawPath := tmpRaw.Name()
	_ = tmpRaw.Close()
	defer func() { _ = os.Remove(rawPath) }()

	runCtx, cancel := context.WithTimeout(ctx, cfg.WaveformTimeout)
	defer cancel()
	_, err = runner.RunWithOptions(runCtx, ffmpegExe, []string{
		"-y", "-v", "error",
		"-i", srcPath,
		"-vn", "-ac", "1", "-ar", strconv.Itoa(cfg.WaveformSampleRateHz),
		"-f", "f32le", rawPath,
	}, runner.RunOptions{})
	if err != nil {
		return "", err
	}

	peaks, samples, err := readWaveform(ctx, rawPath, cfg.WaveformMaxBuckets)
	if err != nil || samples == 0 {
		return "", err
	}

	durMs := int64(math.Round(meta.DurationSec * 1000.0))
	if durMs <= 0 {
		durMs = int64(float64(samples) / float64(cfg.WaveformSampleRateHz) * 1000.0)
	}
	payload, err := json.Marshal(waveformFile{
		Peaks:      peaks,
		SampleRate: cfg.WaveformSampleRateHz,
		DurationMs: durMs,
	})
	if err != nil {
		return "", err
	}
	if err := fsutil.WriteFileAtomic(outAbs, payload, 0o644); err != nil {
		return "", err
	}
	return fileName, nil
}

func (p *mediaCachePool) ensureFilmstripCache(ctx context.Context, ffmpegExe, projectDir, srcPath, hash string, meta mediautil.FFprobeResult) (string, int, int, error) {
	cfg := p.svc.editorCfg
	durSec := meta.DurationSec
	if durSec <= 0 {
		durSec = 5.0
	}
	minFrames := 4
	if durSec >= 1.0 {
		minFrames = 12
	}
	maxFrames := cfg.FilmstripMaxCols * cfg.FilmstripMaxRows
	totalFrames := int(math.Round(durSec * 3.0))
	if totalFrames < minFrames {
		totalFrames = minFrames
	}
	if maxFrames > 0 && totalFrames > maxFrames {
		totalFrames = maxFrames
	}
	cols := minIntCache(cfg.FilmstripMaxCols, totalFrames)
	if cols < 1 {
		cols = 1
	}
	rows := (totalFrames + cols - 1) / cols
	totalFrames = cols * rows

	fileName := fmt.Sprintf("%s_%dx%d_v2_strip.jpg", hash, cols, rows)
	outAbs := filepath.Join(filepath.Clean(projectDir), "cache", string(CacheFilmstrips), fileName)
	if err := engine.CheckFile(ctx, outAbs, true); err != nil {
		return "", 0, 0, err
	}
	if _, err := os.Stat(outAbs); err == nil {
		return fileName, cols, rows, nil
	}
	stripDir := filepath.Dir(outAbs)
	if err := os.MkdirAll(stripDir, 0o755); err != nil {
		return "", 0, 0, err
	}

	sampleRate := float64(totalFrames) / durSec
	if sampleRate <= 0 {
		sampleRate = 1.0
	}
	vf := fmt.Sprintf("fps=%.4f,scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:black,tile=%dx%d",
		sampleRate, cfg.FilmstripTileWidth, cfg.FilmstripTileHeight, cfg.FilmstripTileWidth, cfg.FilmstripTileHeight, cols, rows)

	partPath := filepath.Join(stripDir, fmt.Sprintf(".%s.part-%s.jpg", fileName, newEditorID("t")))
	defer func() { _ = os.Remove(partPath) }()

	runCtx, cancel := context.WithTimeout(ctx, cfg.FilmstripTimeout)
	defer cancel()
	_, err := runner.RunWithOptions(runCtx, ffmpegExe, []string{
		"-y", "-v", "error",
		"-i", srcPath,
		"-vf", vf,
		"-frames:v", "1",
		"-q:v", "4",
		partPath,
	}, runner.RunOptions{})
	if err != nil {
		return "", 0, 0, err
	}
	if err := fsutil.PublishTemp(partPath, outAbs); err != nil {
		return "", 0, 0, err
	}
	return fileName, cols, rows, nil
}

func (p *mediaCachePool) ensureProxyCache(ctx context.Context, ffmpegExe, projectDir, srcPath, hash string, meta mediautil.FFprobeResult) (string, error) {
	cfg := p.svc.editorCfg
	fileName := hash + "_preview.mp4"
	outAbs := filepath.Join(filepath.Clean(projectDir), "cache", string(CacheProxies), fileName)
	if err := engine.CheckFile(ctx, outAbs, true); err != nil {
		return "", err
	}
	if _, err := os.Stat(outAbs); err == nil {
		return fileName, nil
	}
	proxyDir := filepath.Dir(outAbs)
	if err := os.MkdirAll(proxyDir, 0o755); err != nil {
		return "", err
	}

	partPath := filepath.Join(proxyDir, fmt.Sprintf(".%s.part-%s.mp4", fileName, newEditorID("t")))
	defer func() { _ = os.Remove(partPath) }()

	args := []string{"-y", "-v", "error", "-i", srcPath}
	if strings.EqualFold(meta.VideoCodec, "h264") {
		// Container remux with faststart and AAC audio when H.264 stream is already WebView2-compatible.
		args = append(args, "-c:v", "copy")
		if meta.HasAudio {
			if mediautil.IsMP4CompatibleAudioCodec(meta.AudioCodec) {
				args = append(args, "-c:a", "copy")
			} else {
				args = append(args, "-c:a", "aac", "-b:a", "128k")
			}
		} else {
			args = append(args, "-an")
		}
		args = append(args, "-movflags", "+faststart", partPath)
	} else {
		// 720p H.264 proxy for ProRes, MXF XAVC, HEVC 10-bit, etc.; full-res original stays used on final export.
		args = append(args,
			"-vf", "scale=-2:'min(720,ih)',format=yuv420p",
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "24",
		)
		if meta.HasAudio {
			args = append(args, "-c:a", "aac", "-b:a", "128k")
		} else {
			args = append(args, "-an")
		}
		args = append(args, "-movflags", "+faststart", partPath)
	}

	runCtx, cancel := context.WithTimeout(ctx, cfg.ProxyTimeout)
	defer cancel()
	if _, err := runner.RunWithOptions(runCtx, ffmpegExe, args, runner.RunOptions{}); err != nil {
		return "", err
	}
	if err := fsutil.PublishTemp(partPath, outAbs); err != nil {
		return "", err
	}
	return fileName, nil
}

// needsProxyOrRemux decides if Windows WebView2 needs a remuxed or 720p proxy MP4 for smooth playback.
func needsProxyOrRemux(ext string, meta mediautil.FFprobeResult) bool {
	extLower := strings.ToLower(strings.TrimSpace(ext))
	switch extLower {
	case ".mkv", ".ts", ".mxf", ".avi", ".flv", ".mov", ".m2ts":
		return true
	case ".mp4", ".m4v", ".webm":
		if !meta.Probed {
			return false
		}
		vcodec := strings.ToLower(strings.TrimSpace(meta.VideoCodec))
		acodec := strings.ToLower(strings.TrimSpace(meta.AudioCodec))
		vOK := vcodec == "" || vcodec == "h264" || vcodec == "vp8" || vcodec == "vp9" || vcodec == "av1"
		aOK := !meta.HasAudio || acodec == "" || acodec == "aac" || acodec == "mp3" || acodec == "opus" || acodec == "vorbis"
		return !(vOK && aOK)
	default:
		return false
	}
}

func readWaveform(ctx context.Context, path string, maxBuckets int) ([]float64, int, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, 0, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return nil, 0, e
	}
	n := int(info.Size() / 4)
	if n == 0 {
		return nil, 0, nil
	}
	buckets := max(1, min(maxBuckets, n))
	peaks := make([]float64, buckets)
	buf := make([]byte, 64<<10)
	b := 0
	end := n / buckets
	for start := 0; start < n; {
		if e := ctx.Err(); e != nil {
			return nil, 0, e
		}
		count := min(n-start, len(buf)/4)
		if _, e = io.ReadFull(f, buf[:count*4]); e != nil {
			return nil, 0, e
		}
		for i := range count {
			if start+i >= end {
				b++
				end = (b + 1) * n / buckets
			}
			v := math.Abs(float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[i*4:]))))
			if v > peaks[b] && !math.IsInf(v, 0) {
				peaks[b] = v
			}
		}
		start += count
	}
	globalMax := 0.0
	for _, v := range peaks {
		globalMax = max(globalMax, v)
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
	return peaks, n, nil
}

func computeMediaHash(absPath string, size, mtimeNano int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", filepath.ToSlash(absPath), size, mtimeNano)))
	return hex.EncodeToString(sum[:])[:16]
}

func validateCacheRef(projectID string, kind CacheKind, fileName string) (pid, cleanName string, err error) {
	pid = strings.TrimSpace(projectID)
	trimmedFile := strings.TrimSpace(fileName)
	cleanName = filepath.Base(trimmedFile)
	if pid == "" || strings.Contains(pid, ":") || strings.Contains(pid, "..") ||
		!kind.Valid() || cleanName == "" || cleanName == "." || cleanName != trimmedFile ||
		strings.Contains(cleanName, "..") || strings.ContainsAny(trimmedFile, "/\\:") {
		return "", "", apperr.Validation("invalid editor cache reference")
	}
	if !isValidCacheFileExt(kind, cleanName) {
		return "", "", apperr.Validation("unsupported editor cache file extension")
	}
	return pid, cleanName, nil
}

func isValidCacheFileExt(kind CacheKind, fileName string) bool {
	lower := strings.ToLower(strings.TrimSpace(fileName))
	switch kind {
	case CacheWaveforms:
		return strings.HasSuffix(lower, ".peaks.json") && len(lower) > len(".peaks.json")
	case CacheAnalysis:
		return strings.HasSuffix(lower, ".json") && len(lower) > len(".json")
	case CacheLUTs:
		return strings.HasSuffix(lower, ".cube") && len(lower) > len(".cube")
	case CacheFilmstrips:
		ext := filepath.Ext(lower)
		return (ext == ".jpg" || ext == ".jpeg") && len(lower) > len(ext)
	case CacheProxies:
		return filepath.Ext(lower) == ".mp4" && len(lower) > len(".mp4")
	default:
		return false
	}
}

// SignProjectCacheURL verifies that projectID exists and passes FileGuard before signing a cache URL.
func (s *Service) SignProjectCacheURL(ctx context.Context, projectID string, kind CacheKind, fileName string) (string, error) {
	ctx = s.withFileGuard(ctx)
	pid, cleanName, err := validateCacheRef(projectID, kind, fileName)
	if err != nil {
		return "", err
	}
	rec, err := s.repo.GetProject(ctx, pid)
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(filepath.Clean(rec.RootDir), "cache", string(kind), cleanName)
	if err := s.checkFile(ctx, candidate, false); err != nil {
		return "", err
	}
	return s.SignCacheURL(rec.ID, kind, cleanName)
}

// SignCacheURL produces a signed /api/editor/cache URL for one generated project cache file.
func (s *Service) SignCacheURL(projectID string, kind CacheKind, fileName string) (string, error) {
	if s.signer == nil {
		return "", apperr.Unavailable("ticket signer is unavailable")
	}
	pid, cleanName, err := validateCacheRef(projectID, kind, fileName)
	if err != nil {
		return "", err
	}
	assetKey := cacheAssetKey(pid, kind, cleanName)
	ttl := s.editorCfg.CacheTicketTTL
	if ttl <= 0 {
		ttl = config.Default(config.ModeDesktop).Editor.CacheTicketTTL
	}
	ticket, err := s.signer.SignTicket(assetKey, security.PurposeEditorCache, ttl)
	if err != nil {
		return "", apperr.Wrap(apperr.CodeInternal, "sign cache ticket", err)
	}
	return fmt.Sprintf("/api/editor/cache?project_id=%s&kind=%s&file=%s&ticket=%s",
		urlQueryEscape(pid), string(kind), urlQueryEscape(cleanName), urlQueryEscape(ticket)), nil
}

// ResolveCacheFile authenticates a signed ticket and returns the sanitized host file path and MIME type.
func (s *Service) ResolveCacheFile(ctx context.Context, projectID, kindStr, fileName, ticket string) (string, string, error) {
	if s.signer == nil {
		return "", "", apperr.Unavailable("ticket signer is unavailable")
	}
	ctx = s.withFileGuard(ctx)
	kind := CacheKind(strings.TrimSpace(kindStr))
	pid, cleanName, err := validateCacheRef(projectID, kind, fileName)
	if err != nil {
		return "", "", err
	}
	assetKey := cacheAssetKey(pid, kind, cleanName)
	if _, err := s.signer.VerifyTicket(ticket, assetKey, security.PurposeEditorCache); err != nil {
		return "", "", apperr.New(apperr.CodeUnauthorized, "invalid or expired editor cache ticket")
	}
	rec, err := s.repo.GetProject(ctx, pid)
	if err != nil {
		return "", "", err
	}
	kindDir := filepath.Join(filepath.Clean(rec.RootDir), "cache", string(kind))
	candidate := filepath.Join(kindDir, cleanName)
	if !fsutil.IsSubpath(kindDir, candidate, false) {
		return "", "", apperr.New(apperr.CodeUnauthorized, "cache path escapes project root")
	}
	realKindDir, err := filepath.EvalSymlinks(kindDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", apperr.NotFound("cache directory not found")
		}
		return "", "", apperr.Wrap(apperr.CodeUnauthorized, "cannot resolve cache directory", err)
	}
	realTarget, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", apperr.NotFound("cache file not found")
		}
		return "", "", apperr.Wrap(apperr.CodeUnauthorized, "cannot resolve cache path", err)
	}
	if !fsutil.IsSubpath(realKindDir, realTarget, false) {
		return "", "", apperr.New(apperr.CodeUnauthorized, "cache path escapes project root")
	}
	info, err := os.Stat(realTarget)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", apperr.NotFound("cache file not found")
		}
		return "", "", apperr.Wrap(apperr.CodeValidation, "cannot inspect cache file", err)
	}
	if !info.Mode().IsRegular() {
		return "", "", apperr.Validation("cache target is not a regular file")
	}
	if !isValidCacheFileExt(kind, realTarget) {
		return "", "", apperr.Validation("unsupported editor cache file extension")
	}
	if err := s.checkFile(ctx, realTarget, false); err != nil {
		return "", "", err
	}
	mimeType := "application/octet-stream"
	switch kind {
	case CacheWaveforms, CacheAnalysis:
		mimeType = "application/json; charset=utf-8"
	case CacheLUTs:
		mimeType = "text/plain; charset=utf-8"
	case CacheFilmstrips:
		mimeType = "image/jpeg"
	case CacheProxies:
		mimeType = "video/mp4"
	}
	return realTarget, mimeType, nil
}

func (s *Service) buildSignedCacheURLs(projectID string, items []domaineditor.MediaItem) map[string]SignedCacheURLs {
	if s.signer == nil || len(items) == 0 {
		return nil
	}
	out := make(map[string]SignedCacheURLs, len(items))
	for _, it := range items {
		urls := SignedCacheURLs{}
		if it.WaveformPath != "" {
			if u, err := s.SignCacheURL(projectID, CacheWaveforms, it.WaveformPath); err == nil {
				urls.WaveformURL = u
			}
		}
		if it.FilmstripPath != "" {
			if u, err := s.SignCacheURL(projectID, CacheFilmstrips, it.FilmstripPath); err == nil {
				urls.FilmstripURL = u
			}
		}
		if it.ProxyPath != "" {
			if u, err := s.SignCacheURL(projectID, CacheProxies, it.ProxyPath); err == nil {
				urls.ProxyURL = u
			}
		}
		if it.BeatsPath != "" {
			if u, err := s.SignCacheURL(projectID, CacheAnalysis, it.BeatsPath); err == nil {
				urls.BeatsURL = u
			}
		}
		if it.TranscriptPath != "" {
			if u, err := s.SignCacheURL(projectID, CacheAnalysis, it.TranscriptPath); err == nil {
				urls.TranscriptURL = u
			}
		}
		if urls.WaveformURL != "" || urls.FilmstripURL != "" || urls.ProxyURL != "" || urls.BeatsURL != "" || urls.TranscriptURL != "" {
			out[it.ID] = urls
		}
	}
	return out
}

func saveAnalysisJSON(ctx context.Context, projectDir, fileName string, v any) error {
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." || cleanName != strings.TrimSpace(fileName) || strings.Contains(cleanName, "..") {
		return apperr.Validation("invalid analysis cache filename")
	}
	outAbs := filepath.Join(filepath.Clean(projectDir), "cache", string(CacheAnalysis), cleanName)
	if err := engine.CheckFile(ctx, outAbs, true); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outAbs), 0o755); err != nil {
		return apperr.Wrap(apperr.CodeInternal, "create analysis cache dir", err)
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return apperr.Wrap(apperr.CodeInternal, "encode analysis json", err)
	}
	if err := fsutil.WriteFileAtomic(outAbs, raw, 0o644); err != nil {
		return apperr.Wrap(apperr.CodeInternal, "write analysis json", err)
	}
	return nil
}

func readAnalysisJSON[T any](ctx context.Context, projectDir, fileName string) (*T, error) {
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." || cleanName != strings.TrimSpace(fileName) || strings.Contains(cleanName, "..") {
		return nil, apperr.Validation("invalid analysis cache filename")
	}
	inAbs := filepath.Join(filepath.Clean(projectDir), "cache", string(CacheAnalysis), cleanName)
	if err := engine.CheckFile(ctx, inAbs, false); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(inAbs)
	if err != nil {
		return nil, err
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, apperr.Wrap(apperr.CodeIntegrity, "decode analysis json", err)
	}
	return &out, nil
}

func cacheAssetKey(projectID string, kind CacheKind, fileName string) string {
	return "editor-cache:" + projectID + ":" + string(kind) + ":" + fileName
}

func minIntCache(a, b int) int {
	if a < b {
		return a
	}
	return b
}
