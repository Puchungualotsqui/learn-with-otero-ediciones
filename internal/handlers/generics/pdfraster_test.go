package generics

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// seedCachedSource places a source PDF where the cache expects it so the test
// does not need a live B2 bucket.
func seedCachedSource(t *testing.T, cache *pdfRasterCache, originalName, repoPDF string) {
	t.Helper()
	data, err := os.ReadFile(repoPDF)
	if err != nil {
		t.Fatalf("read sample pdf: %v", err)
	}
	assetDir := filepath.Join(cache.dir, cache.key(originalName))
	if err := os.MkdirAll(assetDir, 0o755); err != nil {
		t.Fatalf("create asset dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(assetDir, "source.pdf"), data, 0o644); err != nil {
		t.Fatalf("write source pdf: %v", err)
	}
}

func requireTools(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
}

func TestPDFRasterCountsAndRendersPages(t *testing.T) {
	requireTools(t, "qpdf", "pdftoppm")

	const originalName = "recursos/literatura/1primaria/abc/sample.pdf"
	cache := newPDFRasterCache(t.TempDir(), 80, 64<<20, 1)
	seedCachedSource(t, cache, originalName, "../../../static/watermark.pdf")

	pages, err := cache.PageCount(context.Background(), nil, originalName)
	if err != nil {
		t.Fatalf("count pages: %v", err)
	}
	if pages < 1 {
		t.Fatalf("expected at least one page, got %d", pages)
	}

	image, err := cache.RenderPageJPEG(context.Background(), nil, originalName, 1)
	if err != nil {
		t.Fatalf("render page: %v", err)
	}
	if len(image) < 3 || image[0] != 0xFF || image[1] != 0xD8 || image[2] != 0xFF {
		t.Fatalf("expected JPEG output, got %d bytes", len(image))
	}

	// A second request should be served from the on-disk cache without a rerender.
	again, err := cache.RenderPageJPEG(context.Background(), nil, originalName, 1)
	if err != nil {
		t.Fatalf("render page (cached): %v", err)
	}
	if len(again) != len(image) {
		t.Fatalf("cached render size changed: %d vs %d", len(again), len(image))
	}
}
