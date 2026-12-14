package admin

import (
	"frontend/database/sqlite"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestHandleAdminClassModifyRefreshCode(t *testing.T) {
	t.Setenv("ADMIN_PASSWORD", "admin-test-password")
	store, err := sqlite.Init(filepath.Join(t.TempDir(), "school.sqlite"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	class, err := store.CreateClass("Test class", "Description", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}

	body := url.Values{"class_id": {strconv.Itoa(class.Id)}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/admin/class/modify/refresh-code", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	HandleAdminClassModifyRefreshCode(store, rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("refresh code returned %d: %s", rec.Code, rec.Body.String())
	}
	updated, err := store.GetClass(class.Id)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Code == class.Code {
		t.Fatal("admin refresh did not change the class code")
	}
	if !strings.Contains(rec.Body.String(), updated.Code) || !strings.Contains(rec.Body.String(), "Refrescar código") {
		t.Fatalf("refreshed code box did not render new code: %s", rec.Body.String())
	}

	missing := url.Values{"class_id": {"999999"}}.Encode()
	req = httptest.NewRequest(http.MethodPost, "/admin/class/modify/refresh-code", strings.NewReader(missing))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	HandleAdminClassModifyRefreshCode(store, rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing class should return 404, got %d", rec.Code)
	}
}
