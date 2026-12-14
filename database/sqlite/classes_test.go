package sqlite

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfessorClassCreationGeneratesNameAndCode(t *testing.T) {
	store := newTestStore(t)
	if err := store.CreateSchools([]string{"Colegio Dos"}); err != nil {
		t.Fatal(err)
	}

	schools, err := store.ListSchools()
	if err != nil {
		t.Fatal(err)
	}
	var schoolID int
	var schoolName string
	for _, school := range schools {
		if school.Name == "Otero Ediciones" {
			schoolID = school.ID
			schoolName = school.Name
			break
		}
	}
	if schoolID == 0 {
		t.Fatal("seed school not found")
	}

	prof, err := store.CreateUser(NewUser{
		Username:      "prof",
		PlainPassword: "password123",
		FirstName:     "Profe",
		FirstLastName: "Uno",
		Role:          "professor",
		PhoneNumber:   "1",
		Email:         "prof@example.com",
		SchoolIDs:     []int{schoolID},
		Grades:        []string{"1primaria"},
	})
	if err != nil {
		t.Fatal(err)
	}

	first, err := store.CreateClassForProfessor(prof.Username, schoolID, "literatura", "1primaria", "A")
	if err != nil {
		t.Fatal(err)
	}
	if first.Name != schoolName+" - literatura - A - 1" {
		t.Fatalf("unexpected class name: %q", first.Name)
	}
	if first.StudentName != "literatura - A - 1" {
		t.Fatalf("unexpected student class name: %q", first.StudentName)
	}
	if len(first.Code) != classCodeLength || strings.ToUpper(first.Code) != first.Code {
		t.Fatalf("unexpected class code: %q", first.Code)
	}
	if first.SchoolID != schoolID || first.Paralelo != "A" || first.Grade != "1primaria" || first.Subject != "literatura" {
		t.Fatalf("class fields not stored: %+v", first)
	}
	if member, err := store.ClassHasUser(first.Id, prof.Username); err != nil || !member {
		t.Fatalf("creator should be a class member: member=%v err=%v", member, err)
	}

	second, err := store.CreateClassForProfessor(prof.Username, schoolID, "literatura", "1primaria", "A")
	if err != nil {
		t.Fatal(err)
	}
	if second.Name != schoolName+" - literatura - A - 2" {
		t.Fatalf("duplicate name was not numbered: %q", second.Name)
	}
	if second.StudentName != "literatura - A - 2" {
		t.Fatalf("unexpected second student name: %q", second.StudentName)
	}
	if second.Code == first.Code {
		t.Fatal("second class reused the class code")
	}

	withoutParalelo, err := store.CreateClassForProfessor(prof.Username, schoolID, "literatura", "1primaria", "")
	if err != nil {
		t.Fatal(err)
	}
	if withoutParalelo.Name != schoolName+" - literatura - 1" {
		t.Fatalf("unexpected name without paralelo: %q", withoutParalelo.Name)
	}
	if withoutParalelo.StudentName != "literatura - 1" {
		t.Fatalf("unexpected student name without paralelo: %q", withoutParalelo.StudentName)
	}

	loaded, err := store.GetClass(first.Id)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Name != first.Name || loaded.StudentName != first.StudentName || loaded.Code != first.Code {
		t.Fatalf("class did not round-trip: %+v", loaded)
	}

	byCode, err := store.GetClassByCode(strings.ToLower(first.Code))
	if err != nil {
		t.Fatalf("lookup by lowercase code failed: %v", err)
	}
	if byCode.Id != first.Id {
		t.Fatalf("wrong class returned for code: %+v", byCode)
	}

	refreshed, err := store.RefreshClassCode(first.Id)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed == first.Code {
		t.Fatal("refreshing did not change the class code")
	}
	if _, err := store.GetClassByCode(first.Code); !errors.Is(err, ErrClassNotFound) {
		t.Fatalf("old code still resolves: %v", err)
	}
	if _, err := store.GetClassByCode(refreshed); err != nil {
		t.Fatalf("new code does not resolve: %v", err)
	}
}

func TestMigrateBackfillsClassFields(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "legacy.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if _, err := store.DB.Exec(`
		CREATE TABLE classes (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			grade TEXT NOT NULL,
			subject TEXT NOT NULL
		)
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(`
		INSERT INTO classes (id, name, description, grade, subject)
		VALUES (1, 'Legacy class', 'Old class', '1primaria', 'literatura')
	`); err != nil {
		t.Fatal(err)
	}

	if err := store.Migrate(); err != nil {
		t.Fatal(err)
	}

	class, err := store.GetClass(1)
	if err != nil {
		t.Fatal(err)
	}
	if class.StudentName != "Legacy class" {
		t.Fatalf("student name not backfilled: %+v", class)
	}
	if class.Code == "" {
		t.Fatal("class code not backfilled")
	}
	if class.SchoolID != 0 || class.Paralelo != "" {
		t.Fatalf("unexpected backfilled fields: %+v", class)
	}
}
