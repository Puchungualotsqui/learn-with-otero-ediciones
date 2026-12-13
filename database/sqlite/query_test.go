package sqlite

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv("ADMIN_PASSWORD", "admin-test-password")

	store, err := Init(filepath.Join(t.TempDir(), "school.sqlite"), false)
	if err != nil {
		t.Fatalf("init store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func testSchoolID(t *testing.T, store *Store) int {
	t.Helper()
	schools, err := store.ListSchools()
	if err != nil || len(schools) == 0 {
		t.Fatalf("list schools: %v", err)
	}
	return schools[0].ID
}

func TestAssignmentAndSubmissionBatches(t *testing.T) {
	store := newTestStore(t)

	for _, username := range []string{"s1", "s2"} {
		if _, err := store.CreateUser(NewUser{
			Username:      username,
			PlainPassword: "password",
			FirstName:     username,
			FirstLastName: "Student",
			Role:          "student",
			PhoneNumber:   "1",
			Email:         username + "@example.com",
			SchoolIDs:     []int{testSchoolID(t, store)},
			Grades:        []string{"1primaria"},
		}); err != nil {
			t.Fatal(err)
		}
	}

	class, err := store.CreateClass("Literature", "Test", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	for _, username := range []string{"s1", "s2"} {
		if err := store.AddUserToClass(class.Id, username); err != nil {
			t.Fatal(err)
		}
	}

	assignment, err := store.CreateAssignment(class.Id, "Essay", "Write it", "01/01/2030")
	if err != nil {
		t.Fatal(err)
	}
	assignment.Content = []string{"content-a", "content-b"}
	if err := store.UpdateAssignment(class.Id, assignment); err != nil {
		t.Fatal(err)
	}

	for _, username := range []string{"s1", "s2"} {
		submission, err := store.GetSubmission(class.Id, assignment.Id, username)
		if err != nil {
			t.Fatal(err)
		}
		submission.Description = "answer"
		submission.Content = []string{username + "-file"}
		if err := store.UpsertSubmission(class.Id, assignment.Id, submission); err != nil {
			t.Fatal(err)
		}
	}

	assignments, err := store.ListAssignmentsOfClass(class.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(assignments) != 1 || len(assignments[0].Content) != 2 {
		t.Fatalf("assignment content not batched: %+v", assignments)
	}

	submissions, err := store.ListSubmissionsByAssignment(class.Id, assignment.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(submissions) != 2 {
		t.Fatalf("expected 2 submissions, got %d", len(submissions))
	}
	for _, submission := range submissions {
		if len(submission.Content) != 1 {
			t.Fatalf("submission content not batched for %s", submission.Username)
		}
	}

	names, err := store.GetUserDisplayNames([]string{"s1", "s2"})
	if err != nil {
		t.Fatal(err)
	}
	if names["s1"] == "" || names["s2"] == "" {
		t.Fatalf("display names not loaded: %+v", names)
	}

	grades, err := store.ListGradesForUserInClasses([]int{class.Id}, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := grades[class.Id][assignment.Id]; !ok {
		t.Fatalf("grade not loaded: %+v", grades)
	}

	classes, err := store.GetClassesByIDs([]int{class.Id})
	if err != nil {
		t.Fatal(err)
	}
	if classes[class.Id] == nil {
		t.Fatal("class not loaded by id")
	}

	grouped, err := store.ListAssignmentsForClasses([]int{class.Id})
	if err != nil {
		t.Fatal(err)
	}
	if len(grouped[class.Id]) != 1 || len(grouped[class.Id][0].Content) != 2 {
		t.Fatalf("calendar assignment batch is wrong: %+v", grouped)
	}
}

func TestArchiveAssetIsHiddenNotDeleted(t *testing.T) {
	store := newTestStore(t)

	if _, err := store.DB.Exec(`
		INSERT INTO assets (
			subject, grade, name, original_name, url,
			student_visibility, professor_visibility, hidden
		) VALUES (?, ?, ?, ?, ?, 0, 0, 0)
	`, "literatura", "1primaria", "guide", "recursos/literatura/1primaria/guide.pdf", "https://example.invalid/guide.pdf"); err != nil {
		t.Fatal(err)
	}

	assets, err := store.ListAssets("literatura", "1primaria")
	if err != nil {
		t.Fatal(err)
	}
	if len(assets) != 1 {
		t.Fatalf("expected visible asset, got %d", len(assets))
	}

	if err := store.ArchiveAsset("literatura", "1primaria", "guide"); err != nil {
		t.Fatal(err)
	}

	assets, err = store.ListAssets("literatura", "1primaria")
	if err != nil {
		t.Fatal(err)
	}
	if len(assets) != 0 {
		t.Fatalf("archived asset is still visible: %+v", assets)
	}
	if _, err := store.GetAsset("literatura", "1primaria", "guide"); err == nil {
		t.Fatal("archived asset should not be fetchable by its old name")
	}

	var hidden int
	var name string
	if err := store.DB.QueryRow(`
		SELECT hidden, name FROM assets
		WHERE original_name = ? AND subject = ? AND grade = ?
	`, "recursos/literatura/1primaria/guide.pdf", "literatura", "1primaria").Scan(&hidden, &name); err != nil {
		t.Fatal(err)
	}
	if hidden != 1 {
		t.Fatal("asset was not hidden")
	}
	if name != "guide (archived)" {
		t.Fatalf("asset was not renamed in metadata: %q", name)
	}
}

func TestMigrateAddsHiddenColumnToLegacyAssets(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "legacy.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if _, err := store.DB.Exec(`
		CREATE TABLE assets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			subject TEXT NOT NULL,
			grade TEXT NOT NULL,
			name TEXT NOT NULL,
			original_name TEXT NOT NULL,
			url TEXT NOT NULL,
			student_visibility INTEGER NOT NULL DEFAULT 0,
			professor_visibility INTEGER NOT NULL DEFAULT 0,
			UNIQUE(subject, grade, name)
		)
	`); err != nil {
		t.Fatal(err)
	}

	if err := store.Migrate(); err != nil {
		t.Fatal(err)
	}

	if _, err := store.DB.Exec(`
		INSERT INTO assets (subject, grade, name, original_name, url, student_visibility, professor_visibility, hidden)
		VALUES ('literatura', '1primaria', 'guide', 'recursos/literatura/1primaria/guide.pdf', 'https://example.invalid/guide.pdf', 0, 0, 0)
	`); err != nil {
		t.Fatalf("hidden column was not added: %v", err)
	}
}

func TestAssetKeyParsing(t *testing.T) {
	subject, grade, filename, ok := parseAssetKey("recursos/literatura/1primaria/abc/guide.pdf")
	if !ok || subject != "literatura" || grade != "1primaria" || filename != "guide.pdf" {
		t.Fatalf("unexpected parse: %q %q %q %v", subject, grade, filename, ok)
	}
	if displayName("20240101120000-guide.pdf") != "guide" {
		t.Fatal("timestamp prefix was not stripped")
	}
}

func TestSearchUsersLoadsClassesInBatch(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.CreateUser(NewUser{
		Username:      "student",
		PlainPassword: "password",
		FirstName:     "Test",
		FirstLastName: "Student",
		Role:          "student",
		PhoneNumber:   "1",
		Email:         "s@example.com",
		SchoolIDs:     []int{testSchoolID(t, store)},
		Grades:        []string{"1primaria"},
	}); err != nil {
		t.Fatal(err)
	}
	class, err := store.CreateClass("Literature", "Test", "1primaria", "literatura")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddUserToClass(class.Id, "student"); err != nil {
		t.Fatal(err)
	}

	users, err := store.SearchUsers("student", "", "", "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || len(users[0].Classes) != 1 || users[0].Classes[0] != class.Id {
		t.Fatalf("search did not hydrate classes: %+v", users)
	}
}

func TestRegisterPendingUserProfileRules(t *testing.T) {
	store := newTestStore(t)

	if err := store.CreateSchools([]string{"Colegio Dos"}); err != nil {
		t.Fatal(err)
	}
	schools, err := store.ListSchools()
	if err != nil || len(schools) < 2 {
		t.Fatalf("expected two schools: %v", err)
	}

	base := NewUser{
		PlainPassword:  "password123",
		FirstName:      "Ana",
		FirstLastName:  "Pérez",
		SecondLastName: "Gómez",
		Role:           "student",
		PhoneNumber:    "70000000",
		Email:          "ana@example.com",
		SchoolIDs:      []int{schools[0].ID, schools[1].ID},
		Grades:         []string{"1primaria", "2primaria"},
	}

	_, err = store.RegisterPendingUser(RegistrationInput{
		NewUser:               base,
		VerificationCodeHash:  "hash",
		VerificationExpiresAt: time.Now().Add(time.Hour),
	})
	if !errors.Is(err, ErrProfileInvalid) {
		t.Fatalf("expected student profile to be rejected, got %v", err)
	}

	base.Role = "professor"
	user, err := store.RegisterPendingUser(RegistrationInput{
		NewUser:               base,
		VerificationCodeHash:  "hash",
		VerificationExpiresAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if user.EmailVerified {
		t.Fatal("pending professor should be unverified")
	}
	if len(user.Schools) != 2 || len(user.Grades) != 2 {
		t.Fatalf("professor associations not stored: %+v", user)
	}

	base.FirstName = "Ana María"
	base.PlainPassword = "another-password"
	refreshed, err := store.RegisterPendingUser(RegistrationInput{
		NewUser:               base,
		VerificationCodeHash:  "new-hash",
		VerificationExpiresAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Username != user.Username || refreshed.FirstName != "Ana María" {
		t.Fatalf("pending registration was not refreshed: %+v", refreshed)
	}

	if _, err := store.CreateUser(NewUser{
		Username:      "verified",
		PlainPassword: "password123",
		FirstName:     "Verified",
		FirstLastName: "User",
		Role:          "student",
		PhoneNumber:   "70000001",
		Email:         "taken@example.com",
		SchoolIDs:     []int{schools[0].ID},
		Grades:        []string{"1primaria"},
	}); err != nil {
		t.Fatal(err)
	}

	_, err = store.RegisterPendingUser(RegistrationInput{
		NewUser: NewUser{
			PlainPassword:  "password123",
			FirstName:      "Otra",
			FirstLastName:  "Persona",
			SecondLastName: "Prueba",
			Role:           "student",
			PhoneNumber:    "70000002",
			Email:          "taken@example.com",
			SchoolIDs:      []int{schools[0].ID},
			Grades:         []string{"1primaria"},
		},
		VerificationCodeHash:  "hash",
		VerificationExpiresAt: time.Now().Add(time.Hour),
	})
	if !errors.Is(err, ErrEmailInUse) {
		t.Fatalf("expected verified email to be rejected, got %v", err)
	}
}

func TestUpdateSchoolsRefusesToDeleteAssignedSchool(t *testing.T) {
	store := newTestStore(t)
	schoolID := testSchoolID(t, store)

	if _, err := store.CreateUser(NewUser{
		Username:      "assigned",
		PlainPassword: "password123",
		FirstName:     "Assigned",
		FirstLastName: "User",
		Role:          "student",
		PhoneNumber:   "70000003",
		Email:         "assigned@example.com",
		SchoolIDs:     []int{schoolID},
		Grades:        []string{"1primaria"},
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.UpdateSchools(nil, nil, []int{schoolID}); err == nil {
		t.Fatal("expected deleting an assigned school to fail")
	}
}
