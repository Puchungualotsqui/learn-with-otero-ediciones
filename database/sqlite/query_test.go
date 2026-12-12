package sqlite

import (
	"path/filepath"
	"strings"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv("ENC_KEY", strings.Repeat("k", 32))
	t.Setenv("ADMIN_PASSWORD", "admin-test-password")

	store, err := Init(filepath.Join(t.TempDir(), "school.sqlite"), false)
	if err != nil {
		t.Fatalf("init store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestAssignmentAndSubmissionBatches(t *testing.T) {
	store := newTestStore(t)

	for _, username := range []string{"s1", "s2"} {
		if _, err := store.CreateUser(username, "password", username, "Student", "student", "School", "1primaria", username+"@example.com", "1"); err != nil {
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
	if _, err := store.CreateUser("student", "password", "Test", "Student", "student", "School", "1primaria", "s@example.com", "1"); err != nil {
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
