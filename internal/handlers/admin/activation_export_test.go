package admin

import (
	"fmt"
	"frontend/database/models"
	"frontend/database/sqlite"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminActivationCodesExports(t *testing.T) {
	store := newActivationAdminStore(t)

	batch, err := store.CreateActivationBatch("Lote export", "literatura", "1primaria", 3)
	if err != nil {
		t.Fatal(err)
	}
	codes, err := store.ListActivationCodesByBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}

	if err := store.SetActivationCodeState(codes[0].ID, models.ActivationStateInvalid); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(`
		UPDATE activation_codes
		SET state = ?, used_by = ?, used_school = ?, used_at = ?
		WHERE id = ?
	`, models.ActivationStateUsed, "student", "Colegio Prueba", "2026-01-02T10:00:00Z", codes[1].ID); err != nil {
		t.Fatal(err)
	}

	invalidCode := codes[0].Code
	usedCode := codes[1].Code
	validCode := codes[2].Code

	export := func(handler func(*sqlite.Store, http.ResponseWriter, *http.Request), format string, extra string) *httptest.ResponseRecorder {
		url := fmt.Sprintf("/admin/subject/codes/batch/export/%s?batch_id=%d%s", format, batch.ID, extra)
		req := httptest.NewRequest(http.MethodGet, url, nil)
		rec := httptest.NewRecorder()
		handler(store, rec, req)
		return rec
	}

	rec := export(HandleAdminSubjectCodesBatchExportCSV, "csv", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("csv export returned %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), ".csv") {
		t.Fatalf("unexpected csv headers: %v", rec.Header())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Estado") || !strings.Contains(body, invalidCode) ||
		!strings.Contains(body, usedCode) || !strings.Contains(body, validCode) {
		t.Fatalf("csv export missing codes: %s", body)
	}

	rec = export(HandleAdminSubjectCodesBatchExportCSV, "csv", "&exclude_invalid=1")
	body = rec.Body.String()
	if strings.Contains(body, invalidCode) || !strings.Contains(body, usedCode) || !strings.Contains(body, validCode) {
		t.Fatalf("exclude_invalid filter failed: %s", body)
	}

	rec = export(HandleAdminSubjectCodesBatchExportCSV, "csv", "&exclude_used=1")
	body = rec.Body.String()
	if !strings.Contains(body, invalidCode) || strings.Contains(body, usedCode) || !strings.Contains(body, validCode) {
		t.Fatalf("exclude_used filter failed: %s", body)
	}

	rec = export(HandleAdminSubjectCodesBatchExportCSV, "csv", "&exclude_invalid=1&exclude_used=1")
	body = rec.Body.String()
	if strings.Contains(body, invalidCode) || strings.Contains(body, usedCode) || !strings.Contains(body, validCode) {
		t.Fatalf("combined filters failed: %s", body)
	}

	// Alias for include_* parameters.
	rec = export(HandleAdminSubjectCodesBatchExportCSV, "csv", "&include_used=false")
	body = rec.Body.String()
	if strings.Contains(body, usedCode) {
		t.Fatalf("include_used=false alias failed: %s", body)
	}

	rec = export(HandleAdminSubjectCodesBatchExportPDF, "pdf", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("pdf export returned %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/pdf" ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), ".pdf") {
		t.Fatalf("unexpected pdf headers: %v", rec.Header())
	}
	pdfBody := rec.Body.String()
	if !strings.HasPrefix(pdfBody, "%PDF-1.4") || !strings.Contains(pdfBody, "%%EOF") {
		t.Fatal("pdf export is not a valid-looking PDF")
	}
	if !strings.Contains(pdfBody, invalidCode) || !strings.Contains(pdfBody, usedCode) || !strings.Contains(pdfBody, validCode) {
		t.Fatal("pdf export missing codes")
	}

	rec = export(HandleAdminSubjectCodesBatchExportPDF, "pdf", "&exclude_invalid=1&exclude_used=1")
	pdfBody = rec.Body.String()
	if strings.Contains(pdfBody, invalidCode) || strings.Contains(pdfBody, usedCode) || !strings.Contains(pdfBody, validCode) {
		t.Fatal("pdf export filters did not apply")
	}

	req := httptest.NewRequest(http.MethodGet, "/admin/subject/codes/batch/export/pdf?batch_id=999999", nil)
	rec = httptest.NewRecorder()
	HandleAdminSubjectCodesBatchExportPDF(store, rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing batch export should return 404, got %d", rec.Code)
	}
}
