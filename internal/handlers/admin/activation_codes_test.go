package admin

import (
	"fmt"
	"frontend/database/models"
	"frontend/database/sqlite"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func newActivationAdminStore(t *testing.T) *sqlite.Store {
	t.Helper()
	t.Setenv("ADMIN_PASSWORD", "admin-test-password")
	store, err := sqlite.Init(filepath.Join(t.TempDir(), "school.sqlite"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func adminFormPost(t *testing.T, handler func(http.ResponseWriter, *http.Request), values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func TestAdminActivationCodesFlow(t *testing.T) {
	store := newActivationAdminStore(t)

	rec := adminFormPost(t, func(w http.ResponseWriter, r *http.Request) {
		HandleAdminSubjectCodesCreate(store, w, r)
	}, url.Values{
		"name":    {"Lote prueba"},
		"subject": {"literatura"},
		"grade":   {"1primaria"},
		"count":   {"2"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create batch returned %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("HX-Redirect"); got != "/admin/subject/codes" {
		t.Fatalf("unexpected redirect: %q", got)
	}

	batches, err := store.ListActivationBatches()
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 1 || batches[0].Total != 2 || batches[0].Valid != 2 {
		t.Fatalf("unexpected batches after create: %+v", batches)
	}
	batch := batches[0]
	codes, err := store.ListActivationCodesByBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 2 {
		t.Fatalf("expected 2 codes, got %d", len(codes))
	}

	// Invalid input renders the modal with an error instead of creating a batch.
	rec = adminFormPost(t, func(w http.ResponseWriter, r *http.Request) {
		HandleAdminSubjectCodesCreate(store, w, r)
	}, url.Values{"name": {""}, "subject": {"literatura"}, "grade": {"1primaria"}, "count": {"2"}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Ingresa un nombre para el lote.") {
		t.Fatalf("expected validation message: %s", rec.Body.String())
	}

	// Batch page lists codes and used metadata columns.
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/admin/subject/codes/batch?batch_id=%d", batch.ID), nil)
	req.Header.Set("HX-Request", "true")
	rec = httptest.NewRecorder()
	HandleAdminSubjectCodesBatch(store, rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("batch page returned %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, codes[0].Code) || !strings.Contains(body, "Estudiante") || !strings.Contains(body, "Colegio") || !strings.Contains(body, "Usado el") {
		t.Fatalf("batch page missing expected data: %s", body)
	}

	// Toggle one code invalid and then valid again.
	rec = adminFormPost(t, func(w http.ResponseWriter, r *http.Request) {
		HandleAdminSubjectCodesToggle(store, w, r)
	}, url.Values{"code_id": {fmt.Sprint(codes[0].ID)}})
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle returned %d: %s", rec.Code, rec.Body.String())
	}
	code, err := store.GetActivationCode(codes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if code.State != models.ActivationStateInvalid {
		t.Fatalf("code should be invalid, got %+v", code)
	}
	rec = adminFormPost(t, func(w http.ResponseWriter, r *http.Request) {
		HandleAdminSubjectCodesToggle(store, w, r)
	}, url.Values{"code_id": {fmt.Sprint(codes[0].ID)}})
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle back returned %d: %s", rec.Code, rec.Body.String())
	}
	code, err = store.GetActivationCode(codes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if code.State != models.ActivationStateValid {
		t.Fatalf("code should be valid again, got %+v", code)
	}

	// Invalidate the whole batch, then reactivate invalid codes.
	rec = adminFormPost(t, func(w http.ResponseWriter, r *http.Request) {
		HandleAdminSubjectCodesBatchInvalidate(store, w, r)
	}, url.Values{"batch_id": {fmt.Sprint(batch.ID)}})
	if rec.Code != http.StatusOK {
		t.Fatalf("invalidate batch returned %d: %s", rec.Code, rec.Body.String())
	}
	updatedBatch, err := store.GetActivationBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedBatch.Invalid != 2 || updatedBatch.Valid != 0 {
		t.Fatalf("batch was not fully invalidated: %+v", updatedBatch)
	}
	rec = adminFormPost(t, func(w http.ResponseWriter, r *http.Request) {
		HandleAdminSubjectCodesBatchReactivate(store, w, r)
	}, url.Values{"batch_id": {fmt.Sprint(batch.ID)}})
	if rec.Code != http.StatusOK {
		t.Fatalf("reactivate batch returned %d: %s", rec.Code, rec.Body.String())
	}
	updatedBatch, err = store.GetActivationBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedBatch.Invalid != 0 || updatedBatch.Valid != 2 {
		t.Fatalf("batch was not fully reactivated: %+v", updatedBatch)
	}

	// Management page lists batches.
	req = httptest.NewRequest(http.MethodGet, "/admin/subject/codes", nil)
	req.Header.Set("HX-Request", "true")
	rec = httptest.NewRecorder()
	HandleAdminSubjectCodesDefault(store, rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Lote prueba") || !strings.Contains(rec.Body.String(), "Invalidar todos") {
		t.Fatalf("codes page missing batch list: %s", rec.Body.String())
	}
}
