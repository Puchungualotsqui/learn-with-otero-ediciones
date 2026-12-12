package generics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"frontend/storage"
)

const defaultPageRenderDPI = 120

// pdfProxyClient is used only on the server to download the source PDF from B2
// before rasterizing it. Its signed URL is never exposed to the browser.
var pdfProxyClient = &http.Client{Timeout: 120 * time.Second}

// pdfRasterCache renders PDF pages to JPEG images on demand and caches both the
// source PDF and the rendered pages on local disk.
//
// It is designed for small hosts: only the pages a reader actually scrolls to
// are rendered, renders are serialized, and the total cache size is capped.
type pdfRasterCache struct {
	dir      string
	dpi      int
	maxBytes int64
	sem      chan struct{}
	locks    sync.Map // key -> *sync.Mutex

	mu        sync.Mutex
	lastEvict time.Time
}

var (
	rasterOnce sync.Once
	rasterInst *pdfRasterCache
)

func getPDFRaster() *pdfRasterCache {
	rasterOnce.Do(func() {
		rasterInst = newPDFRasterCache(
			envOrStr("PDF_CACHE_DIR", defaultPDFCacheDir()),
			envIntDefault("PDF_RASTER_DPI", defaultPageRenderDPI),
			int64(envIntDefault("PDF_CACHE_MAX_MB", 1024))*1024*1024,
			envIntDefault("PDF_RASTER_CONCURRENCY", 1),
		)
	})
	return rasterInst
}

// defaultPDFCacheDir keeps the cache next to the database file, which is the
// writable location on hardened systemd hosts (ProtectSystem=strict).
func defaultPDFCacheDir() string {
	dbPath := envOrStr("DB_PATH", filepath.Join("data", "school.sqlite"))
	return filepath.Join(filepath.Dir(dbPath), "pdf-cache")
}

func newPDFRasterCache(dir string, dpi int, maxBytes int64, concurrency int) *pdfRasterCache {
	if dpi <= 0 {
		dpi = defaultPageRenderDPI
	}
	if maxBytes <= 0 {
		maxBytes = 1024 * 1024 * 1024
	}
	if concurrency <= 0 {
		concurrency = 1
	}
	return &pdfRasterCache{
		dir:      dir,
		dpi:      dpi,
		maxBytes: maxBytes,
		sem:      make(chan struct{}, concurrency),
	}
}

func envOrStr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envIntDefault(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func (c *pdfRasterCache) key(originalName string) string {
	sum := sha256.Sum256([]byte(originalName))
	return hex.EncodeToString(sum[:12])
}

func (c *pdfRasterCache) lockFor(key string) *sync.Mutex {
	value, _ := c.locks.LoadOrStore(key, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// ensureSource guarantees a local copy of the source PDF and returns its path.
// The download happens at most once per asset until the cache is evicted.
func (c *pdfRasterCache) ensureSource(ctx context.Context, b2 *storage.B2Storage, originalName string) (string, error) {
	key := c.key(originalName)
	dir := filepath.Join(c.dir, key)
	src := filepath.Join(dir, "source.pdf")

	if info, err := os.Stat(src); err == nil && info.Size() > 0 {
		_ = os.Chtimes(src, time.Now(), time.Now())
		return src, nil
	}

	lock := c.lockFor(key)
	lock.Lock()
	defer lock.Unlock()

	if info, err := os.Stat(src); err == nil && info.Size() > 0 {
		return src, nil
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create cache dir: %w", err)
	}

	link, err := b2.GetTemporaryLink(ctx, originalName, 5*time.Minute)
	if err != nil {
		return "", fmt.Errorf("get source link: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", fmt.Errorf("build source request: %w", err)
	}
	req.Header.Set("Accept-Encoding", "identity")

	resp, err := pdfProxyClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download source: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download source: status %d", resp.StatusCode)
	}

	tmp, err := os.CreateTemp(dir, "source-*.part")
	if err != nil {
		return "", fmt.Errorf("create temp source: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write source: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temp source: %w", err)
	}
	if err := os.Rename(tmpName, src); err != nil {
		return "", fmt.Errorf("persist source: %w", err)
	}

	c.maybeEvict()
	return src, nil
}

// PageCount returns the number of pages in the asset, caching the result.
func (c *pdfRasterCache) PageCount(ctx context.Context, b2 *storage.B2Storage, originalName string) (int, error) {
	src, err := c.ensureSource(ctx, b2, originalName)
	if err != nil {
		return 0, err
	}

	pagesFile := filepath.Join(c.dir, c.key(originalName), "pages")
	if data, err := os.ReadFile(pagesFile); err == nil {
		if pages, convErr := strconv.Atoi(strings.TrimSpace(string(data))); convErr == nil && pages > 0 {
			return pages, nil
		}
	}

	out, err := exec.CommandContext(ctx, "qpdf", "--show-npages", src).Output()
	if err != nil {
		return 0, fmt.Errorf("count pages: %w", err)
	}
	pages, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pages <= 0 {
		return 0, fmt.Errorf("count pages: unexpected output %q", strings.TrimSpace(string(out)))
	}

	_ = os.WriteFile(pagesFile, []byte(strconv.Itoa(pages)), 0o644)
	return pages, nil
}

// RenderPageJPEG returns page as a cached JPEG, rendering it on first request.
func (c *pdfRasterCache) RenderPageJPEG(ctx context.Context, b2 *storage.B2Storage, originalName string, page int) ([]byte, error) {
	if page <= 0 {
		return nil, errors.New("invalid page number")
	}

	src, err := c.ensureSource(ctx, b2, originalName)
	if err != nil {
		return nil, err
	}

	key := c.key(originalName)
	dir := filepath.Join(c.dir, key)
	imgPath := filepath.Join(dir, fmt.Sprintf("p%d.jpg", page))

	if data, err := os.ReadFile(imgPath); err == nil && len(data) > 0 {
		_ = os.Chtimes(imgPath, time.Now(), time.Now())
		return data, nil
	}

	lock := c.lockFor(key + ":" + strconv.Itoa(page))
	lock.Lock()
	defer lock.Unlock()

	if data, err := os.ReadFile(imgPath); err == nil && len(data) > 0 {
		return data, nil
	}

	// Bound concurrent renderer processes; a 1 vCPU host should render one page
	// at a time so a reader scrolling quickly cannot thrash the CPU.
	c.sem <- struct{}{}
	defer func() { <-c.sem }()

	outBase := filepath.Join(dir, fmt.Sprintf("p%d", page))
	cmd := exec.CommandContext(ctx, "pdftoppm",
		"-f", strconv.Itoa(page),
		"-l", strconv.Itoa(page),
		"-r", strconv.Itoa(c.dpi),
		"-jpeg", "-jpegopt", "quality=85,optimize=y",
		"-singlefile",
		src, outBase,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("render page %d: %w (%s)", page, err, strings.TrimSpace(string(out)))
	}

	data, err := os.ReadFile(imgPath)
	if err != nil {
		return nil, fmt.Errorf("read rendered page: %w", err)
	}

	c.maybeEvict()
	return data, nil
}

// maybeEvict trims the cache to 80% of its cap, deleting the least recently
// used asset directories first. It runs at most once per minute.
func (c *pdfRasterCache) maybeEvict() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.lastEvict.IsZero() && time.Since(c.lastEvict) < time.Minute {
		return
	}
	c.lastEvict = time.Now()

	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}

	type cacheEntry struct {
		path string
		size int64
		mod  time.Time
	}
	var items []cacheEntry
	var total int64
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(c.dir, entry.Name())
		size, mod := dirUsage(path)
		items = append(items, cacheEntry{path: path, size: size, mod: mod})
		total += size
	}

	if total <= c.maxBytes {
		return
	}

	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	target := c.maxBytes * 8 / 10
	for _, item := range items {
		if total <= target {
			break
		}
		if err := os.RemoveAll(item.path); err == nil {
			total -= item.size
		}
	}
}

func dirUsage(path string) (int64, time.Time) {
	var total int64
	var newest time.Time
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil
		}
		if !entry.IsDir() {
			total += info.Size()
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return nil
	})
	return total, newest
}
