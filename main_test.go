package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestStaticFileServerServesModulesAndCachesVendorAssets(t *testing.T) {
	if _, err := os.Stat("static/vendor/pdfjs/pdf.min.mjs"); err != nil {
		t.Skip("vendored assets not present")
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/vendor/pdfjs/pdf.min.mjs", nil)
	staticFileServer().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if contentType := rec.Header().Get("Content-Type"); contentType != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected module content type: %q", contentType)
	}
	if cache := rec.Header().Get("Cache-Control"); cache == "" {
		t.Fatal("missing cache header for vendored asset")
	}
}
