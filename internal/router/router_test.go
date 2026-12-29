package router_test

import (
	"frontend/database/models"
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
	t.Setenv("ADMIN_PASSWORD", "admin-test-password")

	store, err := sqlite.Init(filepath.Join(t.TempDir(), "school.sqlite"), false)
	if err != nil {
		t.Fatalf("init database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	return store, router.New(store, (*storage.B2Storage)(nil), opts)
}

func createTestUser(t *testing.T, store *sqlite.Store, username, password, role, email string) {
	t.Helper()

	schools, err := store.ListSchools()
	if err != nil {
		t.Fatalf("list schools: %v", err)
	}

	var schoolIDs []int
	var grades []string
	if role != "admin" {
		if len(schools) == 0 {
			t.Fatal("test database has no schools")
		}
		schoolIDs = []int{schools[0].ID}
		grades = []string{"1primaria"}
	}

	if _, err := store.CreateUser(sqlite.NewUser{
		Username:      username,
		PlainPassword: password,
		FirstName:     "Test",
		FirstLastName: "User",
		Role:          role,
		PhoneNumber:   "123",
		Email:         email,
		SchoolIDs:     schoolIDs,
		Grades:        grades,
	}); err != nil {
		t.Fatalf("create test user: %v", err)
	}
}

func activateStudentSubject(t *testing.T, store *sqlite.Store, username, subject string) {
	t.Helper()
	if _, err := store.DB.Exec(`
		INSERT OR IGNORE INTO student_subjects (username, subject, code_id, activated_at)
		VALUES (?, ?, 0, ?)
	`, username, subject, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("activate student subject: %v", err)
	}
}

type testMailer struct {
	verificationCode  string
	resetCode         string
	changeCode        string
	verificationSends int
	resetSends        int
	changeSends       int
}

func (m *testMailer) SendVerificationEmail(_, _, code string) error {
	m.verificationCode = code
	m.verificationSends++
	return nil
}

func (m *testMailer) SendPasswordResetEmail(_, _, code string) error {
	m.resetCode = code
	m.resetSends++
	return nil
}

func (m *testMailer) SendAccountChangeEmail(_, _, _, code string) error {
	m.changeCode = code
	m.changeSends++
	return nil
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

func htmxRequestWithSession(method, path, body, sessionID, csrfToken string) *http.Request {
	req := requestWithSession(method, path, body, sessionID, csrfToken)
	req.Header.Set("HX-Request", "true")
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

	createTestUser(t, store, "student", "correct-password", "student", "s@example.com")

	first := url.Values{"email": {"s@example.com"}, "password": {"wrong"}}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/login", first.Encode(), "", ""))
	if !strings.Contains(rec.Body.String(), "incorrectos") {
		t.Fatalf("expected generic login error, got %q", rec.Body.String())
	}

	second := url.Values{"email": {"s@example.com"}, "password": {"correct-password"}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/login", second.Encode(), "", ""))
	if !strings.Contains(rec.Body.String(), "Demasiados intentos") {
		t.Fatalf("expected rate-limit message, got %q", rec.Body.String())
	}
}

func TestLoginCreatesSessionAndCSRFCookie(t *testing.T) {
	_, app := newTestApp(t)
	token, _ := csrfTokenFrom(t, app)

	form := url.Values{"email": {"otero_ediciones@gmail.com"}, "password": {"admin-test-password"}}
	req := htmxRequestWithSession(http.MethodPost, "/login", form.Encode(), "", "")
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

func TestAdminCanLoginWithBareUsernameOnly(t *testing.T) {
	store, app := newTestApp(t)
	createTestUser(t, store, "student1", "student-pass", "student", "student1@example.com")

	// The admin account may sign in with the bare username "admin".
	adminForm := url.Values{"email": {"admin"}, "password": {"admin-test-password"}}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/login", adminForm.Encode(), "", ""))
	if redirect := rec.Header().Get("HX-Redirect"); redirect != "/" || sessionFrom(rec) == "" {
		t.Fatalf("admin login with bare username failed: %q %s", redirect, rec.Body.String())
	}

	// Every other account must still sign in with its email address.
	studentForm := url.Values{"email": {"student1"}, "password": {"student-pass"}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/login", studentForm.Encode(), "", ""))
	if !strings.Contains(rec.Body.String(), "incorrectos") {
		t.Fatalf("non-admin bare username login should be rejected, got %q", rec.Body.String())
	}
}

func TestAdminRoutesRequireAdminRole(t *testing.T) {
	store, app := newTestApp(t)
	token, _ := csrfTokenFrom(t, app)

	createTestUser(t, store, "student", "student-pass", "student", "s@example.com")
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

	createTestUser(t, store, "student", "student-pass", "student", "s@example.com")
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}
	activateStudentSubject(t, store, "student", "literatura")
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

	createTestUser(t, store, "student", "student-pass", "student", "s@example.com")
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

	createTestUser(t, store, "first", "password", "student", "f@example.com")
	createTestUser(t, store, "late", "password", "student", "l@example.com")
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

	createTestUser(t, store, "student", "student-pass", "student", "s@example.com")
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}
	activateStudentSubject(t, store, "student", "literatura")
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

	createTestUser(t, store, "student", "student-pass", "student", "s@example.com")
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}
	activateStudentSubject(t, store, "student", "literatura")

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
func TestStudentClassAccessRequiresSubjectActivation(t *testing.T) {
	store, app := newTestApp(t)
	token, _ := csrfTokenFrom(t, app)

	createTestUser(t, store, "student", "student-pass", "student", "s@example.com")
	class, err := store.CreateClass("Literature", "Test class", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateAssignment(class.Id, "Visible only after activation", "", "01/01/2030"); err != nil {
		t.Fatal(err)
	}
	session, err := store.GenerateSession("student")
	if err != nil {
		t.Fatal(err)
	}

	classPath := "/" + itoa(class.Id) + "/asignaciones"
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodGet, classPath, "", session, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected activation popup 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Activar materia") || !strings.Contains(body, "C\u00f3digo de activaci\u00f3n") {
		t.Fatalf("class menu should show activation popup: %s", body)
	}
	if strings.Contains(body, "Visible only after activation") {
		t.Fatal("class content leaked before subject activation")
	}

	batch, err := store.CreateActivationBatch("Lote", "literatura", "1primaria", 1)
	if err != nil {
		t.Fatal(err)
	}
	codes, err := store.ListActivationCodesByBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}

	form := url.Values{
		"code":    {codes[0].Code},
		"subject": {"literatura"},
		"next":    {classPath},
	}.Encode()
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/activate", form, session, token))
	if rec.Code != http.StatusOK {
		t.Fatalf("activate returned %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("HX-Redirect"); got != classPath {
		t.Fatalf("expected redirect to %q, got %q", classPath, got)
	}
	if ok, err := store.HasStudentSubject("student", "literatura"); err != nil || !ok {
		t.Fatalf("subject not activated: ok=%v err=%v", ok, err)
	}

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodGet, classPath, "", session, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("activated class page returned %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Asignaciones") || strings.Contains(rec.Body.String(), "Activar materia") {
		t.Fatalf("class page did not open after activation: %s", rec.Body.String())
	}
}

func TestProfessorCanDeleteClassAndStudentCannot(t *testing.T) {
	store, app := newTestApp(t)
	token, _ := csrfTokenFrom(t, app)

	createTestUser(t, store, "prof", "prof-pass", "professor", "prof@example.com")
	createTestUser(t, store, "student", "student-pass", "student", "s@example.com")
	schools, err := store.ListSchools()
	if err != nil || len(schools) == 0 {
		t.Fatalf("list schools: %v", err)
	}

	class, err := store.CreateClassForProfessor("prof", schools[0].ID, "literatura", "1primaria", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateAssignment(class.Id, "Assignment", "", "01/01/2030"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}
	activateStudentSubject(t, store, "student", "literatura")

	path := "/" + itoa(class.Id) + "/delete"
	studentSession, err := store.GenerateSession("student")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodDelete, path, "", studentSession, token))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("student should not delete class, got %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := store.GetClass(class.Id); err != nil {
		t.Fatalf("class was deleted by student: %v", err)
	}

	profSession, err := store.GenerateSession("prof")
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodDelete, path, "", profSession, token))
	if rec.Code != http.StatusOK {
		t.Fatalf("professor delete returned %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("HX-Redirect"); got != "/" {
		t.Fatalf("expected redirect to home, got %q", got)
	}
	if _, err := store.GetClass(class.Id); err == nil {
		t.Fatal("class still exists after professor deletion")
	}
	assignments, err := store.ListAssignmentsOfClass(class.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(assignments) != 0 {
		t.Fatalf("class assignments were not deleted: %+v", assignments)
	}
}

func TestHomeHidesResourcesTabWithoutVisibleAssets(t *testing.T) {
	store, app := newTestApp(t)

	createTestUser(t, store, "student", "student-pass", "student", "s@example.com")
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

func sessionFrom(rec *httptest.ResponseRecorder) string {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "session_id" && cookie.Value != "" {
			return cookie.Value
		}
	}
	return ""
}

func registerForm(t *testing.T, store *sqlite.Store, role, email string) url.Values {
	t.Helper()
	schools, err := store.ListSchools()
	if err != nil || len(schools) == 0 {
		t.Fatalf("list schools: %v", err)
	}

	values := url.Values{
		"email":            {email},
		"first_name":       {"Ana"},
		"second_name":      {"María"},
		"first_last_name":  {"Pérez"},
		"second_last_name": {"Gómez"},
		"phone":            {"70000000"},
		"role":             {role},
		"password":         {"password123"},
		"password_confirm": {"password123"},
	}

	if role == "student" {
		values.Set("school_id", itoa(schools[0].ID))
		values.Set("grade", "1primaria")
	} else {
		values.Add("school_ids", itoa(schools[0].ID))
		values.Add("grades", "1primaria")
	}
	return values
}

func TestRegistrationVerificationAndLogin(t *testing.T) {
	mailer := &testMailer{}
	store, app := newTestAppWithOptions(t, router.Options{EmailSender: mailer})
	token, _ := csrfTokenFrom(t, app)

	const email = "nueva@example.com"
	form := registerForm(t, store, "student", email)

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/register", form.Encode(), "", token))
	if redirect := rec.Header().Get("HX-Redirect"); !strings.HasPrefix(redirect, "/verify?email=") {
		t.Fatalf("expected verification redirect, got %q: %s", redirect, rec.Body.String())
	}
	if len(mailer.verificationCode) != 6 {
		t.Fatalf("expected a 6-digit verification code, got %q", mailer.verificationCode)
	}

	user, err := store.GetUserByEmail(email)
	if err != nil {
		t.Fatal(err)
	}
	if user.EmailVerified {
		t.Fatal("new registration should start unverified")
	}
	if user.FullName() != "Ana María Pérez Gómez" {
		t.Fatalf("unexpected full name: %q", user.FullName())
	}
	if len(user.Schools) != 1 || len(user.Grades) != 1 {
		t.Fatalf("student profile not stored: %+v", user)
	}

	verify := url.Values{"email": {email}, "code": {mailer.verificationCode}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/verify", verify.Encode(), "", token))
	if rec.Header().Get("HX-Redirect") != "/" {
		t.Fatalf("expected verified redirect, got %q: %s", rec.Header().Get("HX-Redirect"), rec.Body.String())
	}
	session := sessionFrom(rec)
	if session == "" {
		t.Fatal("verification did not create a session")
	}

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodGet, "/", "", session, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("verified home returned %d: %s", rec.Code, rec.Body.String())
	}

	user, err = store.GetUserByEmail(email)
	if err != nil {
		t.Fatal(err)
	}
	if !user.EmailVerified {
		t.Fatal("email was not marked verified")
	}

	login := url.Values{"email": {email}, "password": {"password123"}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/login", login.Encode(), "", token))
	if rec.Header().Get("HX-Redirect") != "/" || sessionFrom(rec) == "" {
		t.Fatalf("verified login failed: %s", rec.Body.String())
	}
}

func TestUnverifiedLoginIsBlocked(t *testing.T) {
	mailer := &testMailer{}
	store, app := newTestAppWithOptions(t, router.Options{EmailSender: mailer})
	token, _ := csrfTokenFrom(t, app)

	const email = "pendiente@example.com"
	form := registerForm(t, store, "student", email)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/register", form.Encode(), "", token))
	if rec.Header().Get("HX-Redirect") == "" {
		t.Fatalf("registration failed: %s", rec.Body.String())
	}

	login := url.Values{"email": {email}, "password": {"password123"}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/login", login.Encode(), "", token))
	if !strings.Contains(rec.Body.String(), "no está verificado") {
		t.Fatalf("expected unverified message, got %q", rec.Body.String())
	}
	if sessionFrom(rec) != "" {
		t.Fatal("unverified account received a session")
	}
}

func TestProfessorCanRegisterMultipleSchoolsAndGrades(t *testing.T) {
	mailer := &testMailer{}
	store, app := newTestAppWithOptions(t, router.Options{EmailSender: mailer})
	token, _ := csrfTokenFrom(t, app)

	if err := store.CreateSchools([]string{"Colegio Secundario"}); err != nil {
		t.Fatal(err)
	}
	schools, err := store.ListSchools()
	if err != nil || len(schools) < 2 {
		t.Fatalf("expected two schools: %v", err)
	}

	const email = "profesor@example.com"
	form := url.Values{
		"email":            {email},
		"first_name":       {"Carlos"},
		"first_last_name":  {"Rojas"},
		"second_last_name": {"Vargas"},
		"phone":            {"71111111"},
		"role":             {"professor"},
		"password":         {"password123"},
		"password_confirm": {"password123"},
		"school_ids":       {itoa(schools[0].ID), itoa(schools[1].ID)},
		"grades":           {"1primaria", "2secundaria"},
	}

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/register", form.Encode(), "", token))
	if redirect := rec.Header().Get("HX-Redirect"); !strings.HasPrefix(redirect, "/verify?email=") {
		t.Fatalf("professor registration failed: %q %s", redirect, rec.Body.String())
	}

	user, err := store.GetUserByEmail(email)
	if err != nil {
		t.Fatal(err)
	}
	if len(user.Schools) != 2 || len(user.Grades) != 2 {
		t.Fatalf("professor profile not stored: %+v", user)
	}
}

func TestPasswordResetFlow(t *testing.T) {
	mailer := &testMailer{}
	store, app := newTestAppWithOptions(t, router.Options{EmailSender: mailer})
	token, _ := csrfTokenFrom(t, app)

	const email = "reset@example.com"
	createTestUser(t, store, "resetuser", "old-password", "student", email)

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/forgot-password", url.Values{"email": {email}}.Encode(), "", token))
	if !strings.Contains(rec.Body.String(), "Si el correo está registrado") {
		t.Fatalf("unexpected forgot-password response: %q", rec.Body.String())
	}
	if len(mailer.resetCode) != 6 {
		t.Fatalf("expected reset code, got %q", mailer.resetCode)
	}

	reset := url.Values{
		"email":            {email},
		"code":             {mailer.resetCode},
		"password":         {"new-password"},
		"password_confirm": {"new-password"},
	}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/reset-password", reset.Encode(), "", token))
	if rec.Header().Get("HX-Redirect") != "/login?reset=1" {
		t.Fatalf("reset failed: %q %s", rec.Header().Get("HX-Redirect"), rec.Body.String())
	}

	oldLogin := url.Values{"email": {email}, "password": {"old-password"}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/login", oldLogin.Encode(), "", token))
	if !strings.Contains(rec.Body.String(), "incorrectos") {
		t.Fatalf("old password still works: %q", rec.Body.String())
	}

	newLogin := url.Values{"email": {email}, "password": {"new-password"}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/login", newLogin.Encode(), "", token))
	if rec.Header().Get("HX-Redirect") != "/" || sessionFrom(rec) == "" {
		t.Fatalf("new password login failed: %q %s", rec.Header().Get("HX-Redirect"), rec.Body.String())
	}
}

func TestAdminUserCreateRouteIsGone(t *testing.T) {
	store, app := newTestApp(t)
	session, err := store.GenerateSession("admin")
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodGet, "/admin/user/create", "", session, ""))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for removed create-user route, got %d", rec.Code)
	}
}

func TestAdminManagesSchools(t *testing.T) {
	store, app := newTestApp(t)
	token, _ := csrfTokenFrom(t, app)
	session, err := store.GenerateSession("admin")
	if err != nil {
		t.Fatal(err)
	}

	add := url.Values{"school_data": {`{"add":["Colegio Nuevo"],"rename":[],"del":[]}`}}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/admin/school/manage/update", add.Encode(), session, token))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Colegios actualizados") {
		t.Fatalf("add school failed: %d %s", rec.Code, rec.Body.String())
	}

	schools, err := store.ListSchools()
	if err != nil {
		t.Fatal(err)
	}
	var created *models.School
	for _, school := range schools {
		if school.Name == "Colegio Nuevo" {
			created = school
		}
	}
	if created == nil {
		t.Fatal("school was not created")
	}

	rename := url.Values{"school_data": {`{"add":[],"rename":[{"id":` + itoa(created.ID) + `,"name":"Colegio Renombrado"}],"del":[]}`}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/admin/school/manage/update", rename.Encode(), session, token))
	if !strings.Contains(rec.Body.String(), "Colegios actualizados") {
		t.Fatalf("rename school failed: %s", rec.Body.String())
	}

	deleteSchool := url.Values{"school_data": {`{"add":[],"rename":[],"del":[` + itoa(created.ID) + `]}`}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, requestWithSession(http.MethodPost, "/admin/school/manage/update", deleteSchool.Encode(), session, token))
	if !strings.Contains(rec.Body.String(), "Colegios actualizados") {
		t.Fatalf("delete school failed: %s", rec.Body.String())
	}

	schools, err = store.ListSchools()
	if err != nil {
		t.Fatal(err)
	}
	for _, school := range schools {
		if school.ID == created.ID {
			t.Fatal("school was not deleted")
		}
	}
}

func TestResendCooldown(t *testing.T) {
	mailer := &testMailer{}
	store, app := newTestAppWithOptions(t, router.Options{EmailSender: mailer})
	token, _ := csrfTokenFrom(t, app)

	const email = "cooldown@example.com"
	form := registerForm(t, store, "student", email)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/register", form.Encode(), "", token))
	if rec.Header().Get("HX-Redirect") == "" {
		t.Fatalf("registration failed: %s", rec.Body.String())
	}
	if mailer.verificationSends != 1 {
		t.Fatalf("expected one verification email, got %d", mailer.verificationSends)
	}

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/verify/resend", url.Values{"email": {email}}.Encode(), "", token))
	if !strings.Contains(rec.Body.String(), "Espera") {
		t.Fatalf("expected resend cooldown message, got %q", rec.Body.String())
	}
	if mailer.verificationSends != 1 {
		t.Fatalf("resend should be blocked during cooldown, sends=%d", mailer.verificationSends)
	}
	if rec.Header().Get("HX-Trigger") == "" {
		t.Fatal("expected resend cooldown trigger header")
	}

	const resetEmail = "cooldownreset@example.com"
	createTestUser(t, store, "cooldownreset", "old-password", "student", resetEmail)

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/forgot-password", url.Values{"email": {resetEmail}}.Encode(), "", token))
	if mailer.resetSends != 1 {
		t.Fatalf("expected one reset email, got %d", mailer.resetSends)
	}
	if rec.Header().Get("HX-Trigger") == "" {
		t.Fatal("expected reset cooldown trigger header")
	}

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/forgot-password", url.Values{"email": {resetEmail}}.Encode(), "", token))
	if mailer.resetSends != 1 {
		t.Fatalf("reset resend should be blocked during cooldown, sends=%d", mailer.resetSends)
	}
	if !strings.Contains(rec.Body.String(), "Si el correo está registrado") {
		t.Fatalf("unexpected second forgot-password response: %q", rec.Body.String())
	}
}

func TestSettingsNameAndPasswordChange(t *testing.T) {
	mailer := &testMailer{}
	store, app := newTestAppWithOptions(t, router.Options{EmailSender: mailer})
	createTestUser(t, store, "student1", "password123", "student", "student1@example.com")
	token, _ := csrfTokenFrom(t, app)
	session, err := store.GenerateSession("student1")
	if err != nil {
		t.Fatal(err)
	}

	// Names require a verification code too.
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/settings/code/name", "", session, token))
	if mailer.changeSends != 1 || mailer.changeCode == "" {
		t.Fatalf("expected a name change code, sends=%d code=%q", mailer.changeSends, mailer.changeCode)
	}
	nameForm := url.Values{
		"first_name":       {"Juan"},
		"second_name":      {"Carlos"},
		"first_last_name":  {"Perez"},
		"second_last_name": {"Gomez"},
		"code":             {mailer.changeCode},
	}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/settings/name", nameForm.Encode(), session, token))
	if redirect := rec.Header().Get("HX-Redirect"); redirect != "/settings?updated=name" {
		t.Fatalf("expected name redirect, got %q: %s", redirect, rec.Body.String())
	}
	updated, err := store.GetUser("student1")
	if err != nil {
		t.Fatal(err)
	}
	if updated.FirstName != "Juan" || updated.SecondName != "Carlos" || updated.FirstLastName != "Perez" || updated.SecondLastName != "Gomez" {
		t.Fatalf("names not updated: %+v", updated)
	}

	// A password change needs a code emailed to the account.
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/settings/code/password", "", session, token))
	if mailer.changeSends != 2 || mailer.changeCode == "" {
		t.Fatalf("expected a password change code, sends=%d code=%q body=%s", mailer.changeSends, mailer.changeCode, rec.Body.String())
	}

	badForm := url.Values{"password": {"newpassword1"}, "password_confirm": {"newpassword1"}, "code": {"000000"}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/settings/password", badForm.Encode(), session, token))
	if !strings.Contains(rec.Body.String(), "Código incorrecto") {
		t.Fatalf("expected wrong-code rejection, got %q", rec.Body.String())
	}

	goodForm := url.Values{"password": {"newpassword1"}, "password_confirm": {"newpassword1"}, "code": {mailer.changeCode}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/settings/password", goodForm.Encode(), session, token))
	if redirect := rec.Header().Get("HX-Redirect"); redirect != "/settings?updated=password" {
		t.Fatalf("expected password redirect, got %q: %s", redirect, rec.Body.String())
	}

	// The new password works and the old one no longer does.
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/login",
		url.Values{"email": {"student1@example.com"}, "password": {"newpassword1"}}.Encode(), "", token))
	if redirect := rec.Header().Get("HX-Redirect"); redirect != "/" {
		t.Fatalf("expected login with new password, got %q: %s", redirect, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/login",
		url.Values{"email": {"student1@example.com"}, "password": {"password123"}}.Encode(), "", token))
	if !strings.Contains(rec.Body.String(), "incorrectos") {
		t.Fatalf("old password should be rejected, got %q", rec.Body.String())
	}
}

func TestSettingsSchoolAndGradeChange(t *testing.T) {
	mailer := &testMailer{}
	store, app := newTestAppWithOptions(t, router.Options{EmailSender: mailer})
	if err := store.CreateSchools([]string{"Colegio Nuevo"}); err != nil {
		t.Fatal(err)
	}
	schools, err := store.ListSchools()
	if err != nil {
		t.Fatal(err)
	}
	if len(schools) < 2 {
		t.Fatalf("expected at least two schools, got %d", len(schools))
	}

	createTestUser(t, store, "student1", "password123", "student", "student1@example.com")
	current, err := store.GetUser("student1")
	if err != nil {
		t.Fatal(err)
	}
	var target *models.School
	for _, school := range schools {
		if !current.HasSchool(school.ID) {
			target = school
			break
		}
	}
	if target == nil {
		t.Fatal("no alternative school to switch to")
	}

	token, _ := csrfTokenFrom(t, app)
	session, err := store.GenerateSession("student1")
	if err != nil {
		t.Fatal(err)
	}

	// School change with a code.
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/settings/code/school", "", session, token))
	if mailer.changeSends != 1 || mailer.changeCode == "" {
		t.Fatalf("expected a school change code, sends=%d code=%q", mailer.changeSends, mailer.changeCode)
	}
	schoolForm := url.Values{"school_id": {itoa(target.ID)}, "code": {mailer.changeCode}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/settings/school", schoolForm.Encode(), session, token))
	if redirect := rec.Header().Get("HX-Redirect"); redirect != "/settings?updated=school" {
		t.Fatalf("expected school redirect, got %q: %s", redirect, rec.Body.String())
	}
	updated, err := store.GetUser("student1")
	if err != nil {
		t.Fatal(err)
	}
	if !updated.HasSchool(target.ID) || len(updated.Schools) != 1 {
		t.Fatalf("school not updated: %+v", updated.Schools)
	}

	// Grade change with a code.
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/settings/code/grade", "", session, token))
	if mailer.changeCode == "" {
		t.Fatal("expected a grade change code")
	}
	gradeForm := url.Values{"grade": {"2primaria"}, "code": {mailer.changeCode}}
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/settings/grade", gradeForm.Encode(), session, token))
	if redirect := rec.Header().Get("HX-Redirect"); redirect != "/settings?updated=grade" {
		t.Fatalf("expected grade redirect, got %q: %s", redirect, rec.Body.String())
	}
	updated, err = store.GetUser("student1")
	if err != nil {
		t.Fatal(err)
	}
	if !updated.HasGrade("2primaria") || len(updated.Grades) != 1 {
		t.Fatalf("grade not updated: %+v", updated.Grades)
	}
}

func TestDuplicateRegistrationDoesNotResendCode(t *testing.T) {
	mailer := &testMailer{}
	store, app := newTestAppWithOptions(t, router.Options{EmailSender: mailer})
	token, _ := csrfTokenFrom(t, app)

	const email = "dup@example.com"
	form := registerForm(t, store, "student", email)

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/register", form.Encode(), "", token))
	if mailer.verificationSends != 1 {
		t.Fatalf("expected one verification email, got %d: %s", mailer.verificationSends, rec.Body.String())
	}

	// A second immediate submission (double click/retry) must not send another code.
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, htmxRequestWithSession(http.MethodPost, "/register", form.Encode(), "", token))
	if mailer.verificationSends != 1 {
		t.Fatalf("duplicate registration sent another email, sends=%d", mailer.verificationSends)
	}
	if redirect := rec.Header().Get("HX-Redirect"); !strings.HasPrefix(redirect, "/verify?email=") {
		t.Fatalf("expected verification redirect, got %q: %s", redirect, rec.Body.String())
	}
}
