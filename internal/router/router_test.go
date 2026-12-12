package router_test

import (
	"frontend/database/sqlite"
	"frontend/internal/router"
	"frontend/storage"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newTestApp(t *testing.T) (*sqlite.Store, http.Handler) {
	t.Helper()
	return newTestAppWithOptions(t, router.Options{})
}

func newTestAppWithOptions(t *testing.T, opts router.Options) (*sqlite.Store, http.Handler) {
	t.Helper()
	t.Setenv("ENC_KEY", strings.Repeat("k", 32))
	t.Setenv("ADMIN_PASSWORD", "admin-test-password")

	store, err := sqlite.Init(filepath.Join(t.TempDir(), "school.sqlite"), false)
	if err != nil {
		t.Fatalf("init database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	return store, router.New(store, (*storage.B2Storage)(nil), opts)
}

func csrfTokenFrom(t *testing.T, handler http.Handler) (string, *http.Cookie) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "csrf_token" && cookie.Value != "" {
			return cookie.Value, cookie
		}
	}
	t.Fatal("csrf token cookie not set")
	return "", nil
}

func requestWithSession(method, path, body, sessionID, csrfToken string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if sessionID != "" {
		req.AddCookie(&http.Cookie{Name: "session_id", Value: sessionID})
	}
	if csrfToken != "" {
		req.AddCookie(&http.Cookie{Name: "csrf_token", Value: csrfToken})
		req.Header.Set("X-CSRF-Token", csrfToken)
	}
	return req
}

func itoa(value int) string {
	return strconv.Itoa(value)
}

func TestSecurityHeadersAndRequestID(t *testing.T) {
	_, app := newTestApp(t)

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatal("missing request id header")
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("unexpected CSP: %q", csp)
	}
	if strings.Contains(csp, "unpkg.com") || strings.Contains(csp, "cdn.jsdelivr.net") {
		t.Fatalf("CSP still allows external script CDNs: %q", csp)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff header")
	}
}

func TestUnauthenticatedRedirectsToLogin(t *testing.T) {
	_, app := newTestApp(t)

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusFound {
		t.Fatalf("expected %d, got %d", http.StatusFound, rec.Code)
	}
	if location := rec.Header().Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login, got %q", location)
	}
}

func TestHTMXUnauthenticatedRequestRedirects(t *testing.T) {
	_, app := newTestApp(t)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if redirect := rec.Header().Get("HX-Redirect"); redirect != "/login" {
		t.Fatalf("expected HX-Redirect /login, got %q", redirect)
	}
}

func TestLoginRateLimitBlocksRepeatedFailures(t *testing.T) {
	store, app := newTestAppWithOptions(t, router.Options{
		LoginMaxAttempts: 1,
		LoginWindow:      time.Minute,
		LoginBlock:       time.Minute,
	})

	if _, err := store.CreateUser("student", "correct-password", "Test", "Student", "student", "School", "1primaria", "s@example.com", "123"); err != nil {
		t.Fatal(err)
	}

	first := url.Values{"username": {"student"}, "password": {"wrong"}}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/login", first.Encode(), "", ""))
	if !strings.Contains(rec.Body.String(), "incorrectos") {
		t.Fatalf("expected generic login error, got %q", rec.Body.String())
	}

	second := url.Values{"username": {"student"}, "password": {"correct-password"}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/login", second.Encode(), "", ""))
	if !strings.Contains(rec.Body.String(), "Demasiados intentos") {
		t.Fatalf("expected rate-limit message, got %q", rec.Body.String())
	}
}

func TestLoginCreatesSessionAndCSRFCookie(t *testing.T) {
	_, app := newTestApp(t)
	token, _ := csrfTokenFrom(t, app)

	form := url.Values{"username": {"admin"}, "password": {"admin-test-password"}}
	req := requestWithSession(http.MethodPost, "/login", form.Encode(), "", "")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("HX-Redirect") != "/" {
		t.Fatalf("expected HX-Redirect, got %q", rec.Header().Get("HX-Redirect"))
	}

	var session string
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "session_id" && cookie.Value != "" {
			session = cookie.Value
		}
	}
	if session == "" {
		t.Fatal("session cookie not set")
	}
	if token == "" {
		t.Fatal("csrf token missing")
	}

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodGet, "/", "", session, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected authenticated home 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAdminRoutesRequireAdminRole(t *testing.T) {
	store, app := newTestApp(t)
	token, _ := csrfTokenFrom(t, app)

	if _, err := store.CreateUser("student", "student-pass", "Test", "Student", "student", "School", "1primaria", "s@example.com", "123"); err != nil {
		t.Fatal(err)
	}
	studentSession, err := store.GenerateSession("student")
	if err != nil {
		t.Fatal(err)
	}
	adminSession, err := store.GenerateSession("admin")
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodGet, "/admin", "", studentSession, ""))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("student admin request: expected 403, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodGet, "/admin", "", adminSession, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin request: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// A protected mutation must reject a missing CSRF header.
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/admin/class/create", "name=x", adminSession, ""))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF: expected 403, got %d", rec.Code)
	}

	// And accept the token issued with the page.
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/admin/class/create", "name=x", adminSession, token))
	if rec.Code == http.StatusForbidden {
		t.Fatalf("valid CSRF token was rejected: %s", rec.Body.String())
	}
}

func TestStudentCannotUpdateSubmissionAfterDeadline(t *testing.T) {
	store, app := newTestApp(t)
	token, _ := csrfTokenFrom(t, app)

	if _, err := store.CreateUser("student", "student-pass", "Test", "Student", "student", "School", "1primaria", "s@example.com", "123"); err != nil {
		t.Fatal(err)
	}
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}
	assignment, err := store.CreateAssignment(class.Id, "Past assignment", "", "01/01/2020")
	if err != nil {
		t.Fatal(err)
	}

	session, err := store.GenerateSession("student")
	if err != nil {
		t.Fatal(err)
	}

	path := "/" + itoa(class.Id) + "/asignaciones/" + itoa(assignment.Id) + "/submission/update"
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, path, "description=late", session, token))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected late submission to be forbidden, got %d: %s", rec.Code, rec.Body.String())
	}

	submission, err := store.GetSubmission(class.Id, assignment.Id, "student")
	if err != nil {
		t.Fatal(err)
	}
	if submission.Description != "" {
		t.Fatalf("late submission was persisted: %q", submission.Description)
	}
}

func TestAdminClassFormDoesNotExposePasswordMaterial(t *testing.T) {
	store, app := newTestApp(t)

	if _, err := store.CreateUser("student", "student-pass", "Test", "Student", "student", "School", "1primaria", "s@example.com", "123"); err != nil {
		t.Fatal(err)
	}
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}

	session, err := store.GenerateSession("admin")
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodGet, "/admin/class/modify/search?class_id="+itoa(class.Id), "", session, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, secretField := range []string{"password_hashed", "password_now_hashed"} {
		if strings.Contains(body, secretField) {
			t.Fatalf("admin class form exposed %q", secretField)
		}
	}
	if !strings.Contains(body, "student") {
		t.Fatal("admin class form did not include the class user")
	}
}

func TestLateStudentJoiningGetsSubmissionRows(t *testing.T) {
	store, _ := newTestApp(t)

	if _, err := store.CreateUser("first", "password", "First", "Student", "student", "School", "1primaria", "f@example.com", "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser("late", "password", "Late", "Student", "student", "School", "1primaria", "l@example.com", "2"); err != nil {
		t.Fatal(err)
	}
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "first"); err != nil {
		t.Fatal(err)
	}
	assignment, err := store.CreateAssignment(class.Id, "Assignment", "", "01/01/2030")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "late"); err != nil {
		t.Fatal(err)
	}

	if _, err := store.GetSubmission(class.Id, assignment.Id, "late"); err != nil {
		t.Fatalf("late student has no submission row: %v", err)
	}
}

func TestStudentCannotGrade(t *testing.T) {
	store, app := newTestApp(t)
	token, _ := csrfTokenFrom(t, app)

	if _, err := store.CreateUser("student", "student-pass", "Test", "Student", "student", "School", "1primaria", "s@example.com", "123"); err != nil {
		t.Fatal(err)
	}
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}
	assignment, err := store.CreateAssignment(class.Id, "Past assignment", "", "01/01/2020")
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.GenerateSession("student")
	if err != nil {
		t.Fatal(err)
	}

	path := "/" + itoa(class.Id) + "/asignaciones/" + itoa(assignment.Id) + "/submission/student/grade"
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, path, "grade=100", session, token))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestAssetViewerNeverExposesStorageURL guards the anti-piracy contract: the
// browser must only ever receive a same-origin streaming path, never the signed
// storage URL used to fetch the PDF from B2.
func TestAssetViewerNeverExposesStorageURL(t *testing.T) {
	store, app := newTestApp(t)

	if _, err := store.CreateUser("student", "student-pass", "Test", "Student", "student", "School", "1primaria", "s@example.com", "123"); err != nil {
		t.Fatal(err)
	}
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}

	const storageURL = "https://b2.example.com/file/private-bucket/recursos/literatura/1primaria/abc/book.pdf?Authorization=secret"
	if _, err := store.DB.Exec(`
		INSERT INTO assets (subject, grade, name, original_name, url, student_visibility, professor_visibility, hidden)
		VALUES (?, ?, ?, ?, ?, 1, 0, 0)
	`, "literatura", "1primaria", "Book", "recursos/literatura/1primaria/abc/book.pdf", storageURL); err != nil {
		t.Fatal(err)
	}

	session, err := store.GenerateSession("student")
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodGet, "/"+itoa(class.Id)+"/recursos/get-asset/Book", "", session, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	wantPagesURL := "/" + itoa(class.Id) + "/recursos/pages/Book"
	wantPageBase := "/" + itoa(class.Id) + "/recursos/page/Book/"
	if !strings.Contains(body, wantPagesURL) || !strings.Contains(body, wantPageBase) {
		t.Fatalf("viewer did not point at the page-image endpoints: %s", body)
	}
	if strings.Contains(body, "b2.example.com") || strings.Contains(body, "Authorization=") {
		t.Fatalf("viewer leaked the storage URL: %s", body)
	}
	if strings.Contains(body, "/recursos/stream/") {
		t.Fatalf("viewer still exposes the raw PDF stream endpoint: %s", body)
	}
}

// TestHomeHidesResourcesTabWithoutVisibleAssets guards the rule that the
// "Recursos" tab only appears for classes that actually have resources the user
// can open.
func TestHomeHidesResourcesTabWithoutVisibleAssets(t *testing.T) {
	store, app := newTestApp(t)

	if _, err := store.CreateUser("student", "student-pass", "Test", "Student", "student", "School", "1primaria", "s@example.com", "123"); err != nil {
		t.Fatal(err)
	}
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}

	session, err := store.GenerateSession("student")
	if err != nil {
		t.Fatal(err)
	}

	renderHome := func() string {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, requestWithSession(http.MethodGet, "/", "", session, ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	if strings.Contains(renderHome(), "/recursos") {
		t.Fatal("home should hide the Recursos tab when the class has no assets")
	}

	if _, err := store.DB.Exec(`
		INSERT INTO assets (subject, grade, name, original_name, url, student_visibility, professor_visibility, hidden)
		VALUES (?, ?, ?, ?, ?, 1, 0, 0)
	`, "literatura", "1primaria", "Book", "recursos/literatura/1primaria/abc/book.pdf", "https://b2.example.com/file/x/book.pdf"); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(renderHome(), "/recursos") {
		t.Fatal("home should show the Recursos tab when the class has a visible asset")
	}
}
