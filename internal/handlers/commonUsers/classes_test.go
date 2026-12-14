package commonUsers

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

func newClassHandlerStore(t *testing.T) *sqlite.Store {
	t.Helper()
	t.Setenv("ADMIN_PASSWORD", "admin-test-password")
	store, err := sqlite.Init(filepath.Join(t.TempDir(), "school.sqlite"), false)
	if err != nil {
		t.Fatalf("init store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func testSchoolsByName(t *testing.T, store *sqlite.Store) map[string]*models.School {
	t.Helper()
	schools, err := store.ListSchools()
	if err != nil {
		t.Fatal(err)
	}
	result := make(map[string]*models.School, len(schools))
	for _, school := range schools {
		result[school.Name] = school
	}
	return result
}

func createClassTestUser(t *testing.T, store *sqlite.Store, username, role string, schoolIDs []int, grades []string) *models.User {
	t.Helper()
	if _, err := store.CreateUser(sqlite.NewUser{
		Username:      username,
		PlainPassword: "password123",
		FirstName:     strings.ToUpper(username[:1]) + username[1:],
		FirstLastName: "Prueba",
		Role:          role,
		PhoneNumber:   "70000000",
		Email:         username + "@example.com",
		SchoolIDs:     schoolIDs,
		Grades:        grades,
	}); err != nil {
		t.Fatalf("create test user %s: %v", username, err)
	}
	user, err := store.GetUser(username)
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func postForm(t *testing.T, handler func(http.ResponseWriter, *http.Request), values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func TestClassCreateHandlerValidatesSchoolAndReturnsCode(t *testing.T) {
	store := newClassHandlerStore(t)
	if err := store.CreateSchools([]string{"Colegio Dos"}); err != nil {
		t.Fatal(err)
	}
	schools := testSchoolsByName(t, store)
	otero := schools["Otero Ediciones"]
	other := schools["Colegio Dos"]
	if otero == nil || other == nil {
		t.Fatal("expected test schools")
	}

	prof := createClassTestUser(t, store, "prof", "professor", []int{otero.ID}, []string{"1primaria"})

	rec := postForm(t, func(w http.ResponseWriter, r *http.Request) {
		HandleClassCreatePost(store, w, r, prof)
	}, url.Values{
		"school_id": {fmt.Sprint(other.ID)},
		"subject":   {"literatura"},
		"grade":     {"1primaria"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for validation error, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "No tienes acceso a ese colegio.") {
		t.Fatalf("missing school rejection message: %s", rec.Body.String())
	}

	rec = postForm(t, func(w http.ResponseWriter, r *http.Request) {
		HandleClassCreatePost(store, w, r, prof)
	}, url.Values{
		"school_id": {fmt.Sprint(otero.ID)},
		"subject":   {"literatura"},
		"grade":     {"1primaria"},
		"paralelo":  {"A"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create returned %d: %s", rec.Code, rec.Body.String())
	}

	classes, err := store.GetClassesByUsername(prof.Username)
	if err != nil {
		t.Fatal(err)
	}
	if len(classes) != 1 {
		t.Fatalf("expected 1 created class, got %d", len(classes))
	}
	class := classes[0]
	if class.Name != "Otero Ediciones - literatura - A - 1" {
		t.Fatalf("unexpected generated name: %q", class.Name)
	}
	if class.StudentName != "literatura - A - 1" {
		t.Fatalf("unexpected student name: %q", class.StudentName)
	}
	if !strings.Contains(rec.Body.String(), "Clase creada") || !strings.Contains(rec.Body.String(), class.Code) {
		t.Fatalf("success modal missing class code: %s", rec.Body.String())
	}

	student := createClassTestUser(t, store, "student", "student", []int{otero.ID}, []string{"1primaria"})
	rec = postForm(t, func(w http.ResponseWriter, r *http.Request) {
		HandleClassCreatePost(store, w, r, student)
	}, url.Values{"school_id": {fmt.Sprint(otero.ID)}, "subject": {"literatura"}, "grade": {"1primaria"}})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("student should not create classes, got %d", rec.Code)
	}
}

func TestClassJoinHandlerEnforcesSchoolAndGrade(t *testing.T) {
	store := newClassHandlerStore(t)
	if err := store.CreateSchools([]string{"Colegio Dos"}); err != nil {
		t.Fatal(err)
	}
	schools := testSchoolsByName(t, store)
	otero := schools["Otero Ediciones"]
	other := schools["Colegio Dos"]

	prof := createClassTestUser(t, store, "prof", "professor", []int{otero.ID}, []string{"1primaria"})
	class, err := store.CreateClassForProfessor(prof.Username, otero.ID, "literatura", "1primaria", "")
	if err != nil {
		t.Fatal(err)
	}

	otherSchoolStudent := createClassTestUser(t, store, "others", "student", []int{other.ID}, []string{"1primaria"})
	otherGradeStudent := createClassTestUser(t, store, "otherg", "student", []int{otero.ID}, []string{"2primaria"})
	goodStudent := createClassTestUser(t, store, "goodst", "student", []int{otero.ID}, []string{"1primaria"})
	lateStudent := createClassTestUser(t, store, "latest", "student", []int{otero.ID}, []string{"1primaria"})

	join := func(student *models.User, code string) *httptest.ResponseRecorder {
		return postForm(t, func(w http.ResponseWriter, r *http.Request) {
			HandleClassJoinPost(store, w, r, student)
		}, url.Values{"code": {code}})
	}

	rec := join(otherSchoolStudent, class.Code)
	if !strings.Contains(rec.Body.String(), "otro colegio") {
		t.Fatalf("expected school rejection reason, got: %s", rec.Body.String())
	}
	if member, _ := store.ClassHasUser(class.Id, otherSchoolStudent.Username); member {
		t.Fatal("student from another school joined the class")
	}

	rec = join(otherGradeStudent, class.Code)
	body := rec.Body.String()
	if !strings.Contains(body, "grado") || !strings.Contains(body, "2° de Primaria") {
		t.Fatalf("expected grade rejection reason, got: %s", body)
	}
	if member, _ := store.ClassHasUser(class.Id, otherGradeStudent.Username); member {
		t.Fatal("student from another grade joined the class")
	}

	rec = join(goodStudent, strings.ToLower(class.Code))
	if !strings.Contains(rec.Body.String(), "Te uniste a la clase") {
		t.Fatalf("expected join success, got: %s", rec.Body.String())
	}
	if member, _ := store.ClassHasUser(class.Id, goodStudent.Username); !member {
		t.Fatal("eligible student was not added to the class")
	}

	rec = join(goodStudent, class.Code)
	if !strings.Contains(rec.Body.String(), "Ya perteneces a esta clase") {
		t.Fatalf("expected already-member message, got: %s", rec.Body.String())
	}

	rec = join(lateStudent, "NOPE2345")
	if !strings.Contains(rec.Body.String(), "No se encontró una clase con ese código.") {
		t.Fatalf("expected invalid-code message, got: %s", rec.Body.String())
	}

	newCode, err := store.RefreshClassCode(class.Id)
	if err != nil {
		t.Fatal(err)
	}
	rec = join(lateStudent, class.Code)
	if !strings.Contains(rec.Body.String(), "No se encontró una clase con ese código.") {
		t.Fatalf("old code was not rejected after refresh: %s", rec.Body.String())
	}
	rec = join(lateStudent, newCode)
	if !strings.Contains(rec.Body.String(), "Te uniste a la clase") {
		t.Fatalf("new code did not allow joining: %s", rec.Body.String())
	}
}

func TestClassStudentsHandlersKickAndRefresh(t *testing.T) {
	store := newClassHandlerStore(t)
	schools := testSchoolsByName(t, store)
	otero := schools["Otero Ediciones"]

	prof := createClassTestUser(t, store, "prof", "professor", []int{otero.ID}, []string{"1primaria"})
	class, err := store.CreateClassForProfessor(prof.Username, otero.ID, "literatura", "1primaria", "")
	if err != nil {
		t.Fatal(err)
	}
	first := createClassTestUser(t, store, "first", "student", []int{otero.ID}, []string{"1primaria"})
	second := createClassTestUser(t, store, "second", "student", []int{otero.ID}, []string{"1primaria"})
	for _, student := range []*models.User{first, second} {
		if err := store.AddUserToClass(class.Id, student.Username); err != nil {
			t.Fatal(err)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	HandleClassStudents(store, rec, req, class.Id, prof)
	if rec.Code != http.StatusOK {
		t.Fatalf("students page returned %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, class.Code) || !strings.Contains(body, "First Prueba") || !strings.Contains(body, "Second Prueba") {
		t.Fatalf("students panel missing expected data: %s", body)
	}

	rec = postForm(t, func(w http.ResponseWriter, r *http.Request) {
		HandleClassKickStudent(store, w, r, class.Id, prof)
	}, url.Values{"username": {first.Username}})
	if rec.Code != http.StatusOK {
		t.Fatalf("kick returned %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "First Prueba") {
		t.Fatalf("kicked student still visible: %s", rec.Body.String())
	}
	if member, _ := store.ClassHasUser(class.Id, first.Username); member {
		t.Fatal("kicked student is still a member")
	}
	if member, _ := store.ClassHasUser(class.Id, second.Username); !member {
		t.Fatal("other student was removed")
	}

	rec = postForm(t, func(w http.ResponseWriter, r *http.Request) {
		HandleClassRefreshCode(store, w, r, class.Id, prof)
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh code returned %d: %s", rec.Code, rec.Body.String())
	}
	refreshed, err := store.GetClass(class.Id)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Code == class.Code {
		t.Fatal("refresh did not change the class code")
	}
	if !strings.Contains(rec.Body.String(), refreshed.Code) {
		t.Fatalf("refreshed panel does not show new code: %s", rec.Body.String())
	}

	rec = postForm(t, func(w http.ResponseWriter, r *http.Request) {
		HandleClassRefreshCode(store, w, r, class.Id, first)
	}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("student should not refresh code, got %d", rec.Code)
	}
}
