package sqlite

import (
	"errors"
	"frontend/database/models"
	"strings"
	"testing"
)

func createActivationStudent(t *testing.T, store *Store, username string) *models.User {
	t.Helper()
	if _, err := store.CreateUser(NewUser{
		Username:      username,
		PlainPassword: "password123",
		FirstName:     "Student",
		FirstLastName: username,
		Role:          "student",
		PhoneNumber:   "70000000",
		Email:         username + "@example.com",
		SchoolIDs:     []int{testSchoolID(t, store)},
		Grades:        []string{"1primaria"},
	}); err != nil {
		t.Fatalf("create activation student %s: %v", username, err)
	}
	user, err := store.GetUser(username)
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestActivationBatchAndCodeLifecycle(t *testing.T) {
	store := newTestStore(t)

	batch, err := store.CreateActivationBatch("Lote literatura", "literatura", "1primaria", 3)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Total != 3 || batch.Valid != 3 || batch.Invalid != 0 || batch.Used != 0 {
		t.Fatalf("unexpected batch counts: %+v", batch)
	}

	codes, err := store.ListActivationCodesByBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 3 {
		t.Fatalf("expected 3 codes, got %d", len(codes))
	}
	seen := make(map[string]bool, len(codes))
	for _, code := range codes {
		if len(code.Code) != activationCodeLength || strings.ToUpper(code.Code) != code.Code {
			t.Fatalf("unexpected activation code format: %q", code.Code)
		}
		if seen[code.Code] {
			t.Fatalf("repeated activation code: %q", code.Code)
		}
		seen[code.Code] = true
		if code.State != models.ActivationStateValid || code.Subject != "literatura" {
			t.Fatalf("unexpected new code: %+v", code)
		}
	}

	secondBatch, err := store.CreateActivationBatch("Lote musica", "musica", "1primaria", 2)
	if err != nil {
		t.Fatal(err)
	}
	secondCodes, err := store.ListActivationCodesByBatch(secondBatch.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range secondCodes {
		if seen[code.Code] {
			t.Fatalf("activation code repeated across batches: %q", code.Code)
		}
	}

	if err := store.SetActivationCodeState(codes[0].ID, models.ActivationStateInvalid); err != nil {
		t.Fatal(err)
	}
	first, err := store.GetActivationCode(codes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if first.State != models.ActivationStateInvalid {
		t.Fatalf("code was not invalidated: %+v", first)
	}
	if err := store.SetActivationCodeState(codes[0].ID, models.ActivationStateValid); err != nil {
		t.Fatal(err)
	}
	first, err = store.GetActivationCode(codes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if first.State != models.ActivationStateValid {
		t.Fatalf("invalid code did not become valid again: %+v", first)
	}

	student := createActivationStudent(t, store, "activestudent")
	activated, err := store.ActivateSubject(student.Username, codes[0].Code, "literatura", student.SchoolNames(), []string{"1primaria"})
	if err != nil {
		t.Fatalf("activate subject: %v", err)
	}
	if activated.State != models.ActivationStateUsed || activated.UsedBy != student.Username || activated.UsedSchool != student.SchoolNames() || activated.UsedAt == "" {
		t.Fatalf("unexpected used code data: %+v", activated)
	}
	if ok, err := store.HasStudentSubject(student.Username, "literatura"); err != nil || !ok {
		t.Fatalf("subject activation was not stored: ok=%v err=%v", ok, err)
	}

	if _, err := store.ActivateSubject(student.Username, codes[0].Code, "literatura", student.SchoolNames(), []string{"1primaria"}); !errors.Is(err, ErrActivationCodeUsed) {
		t.Fatalf("expected used code rejection, got %v", err)
	}
	if err := store.SetActivationCodeState(codes[0].ID, models.ActivationStateValid); !errors.Is(err, ErrActivationCodeUsed) {
		t.Fatalf("used code should not be revalidated, got %v", err)
	}
	if err := store.SetActivationCodeState(codes[0].ID, models.ActivationStateInvalid); !errors.Is(err, ErrActivationCodeUsed) {
		t.Fatalf("used code should not be invalidated, got %v", err)
	}

	other := createActivationStudent(t, store, "otherstudent")
	if _, err := store.ActivateSubject(other.Username, codes[0].Code, "literatura", other.SchoolNames(), []string{"1primaria"}); !errors.Is(err, ErrActivationCodeUsed) {
		t.Fatalf("expected used code rejection for another student, got %v", err)
	}

	if err := store.InvalidateBatchCodes(batch.ID); err != nil {
		t.Fatal(err)
	}
	updatedBatch, err := store.GetActivationBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedBatch.Used != 1 || updatedBatch.Invalid != 2 || updatedBatch.Valid != 0 {
		t.Fatalf("batch invalidation affected the wrong counts: %+v", updatedBatch)
	}
	if _, err := store.ActivateSubject(other.Username, codes[1].Code, "literatura", other.SchoolNames(), []string{"1primaria"}); !errors.Is(err, ErrActivationCodeInvalid) {
		t.Fatalf("invalid code should be rejected, got %v", err)
	}

	if err := store.ReactivateBatchCodes(batch.ID); err != nil {
		t.Fatal(err)
	}
	updatedBatch, err = store.GetActivationBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedBatch.Used != 1 || updatedBatch.Invalid != 0 || updatedBatch.Valid != 2 {
		t.Fatalf("batch reactivation affected the wrong counts: %+v", updatedBatch)
	}
	usedAgain, err := store.GetActivationCode(codes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if usedAgain.State != models.ActivationStateUsed {
		t.Fatalf("used code changed state after batch reactivation: %+v", usedAgain)
	}

	if _, err := store.ActivateSubject(other.Username, secondCodes[0].Code, "literatura", other.SchoolNames(), []string{"1primaria"}); !errors.Is(err, ErrActivationCodeWrongSubject) {
		t.Fatalf("wrong subject code should be rejected, got %v", err)
	}
	if _, err := store.ActivateSubject(other.Username, codes[1].Code, "literatura", other.SchoolNames(), []string{"1primaria"}); err != nil {
		t.Fatalf("valid code failed: %v", err)
	}
	if _, err := store.ActivateSubject(other.Username, codes[2].Code, "literatura", other.SchoolNames(), []string{"1primaria"}); !errors.Is(err, ErrSubjectAlreadyActivated) {
		t.Fatalf("already activated subject should be rejected, got %v", err)
	}

	batches, err := store.ListActivationBatches()
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 2 {
		t.Fatalf("expected 2 batches, got %d", len(batches))
	}
}

func TestActivationBatchValidation(t *testing.T) {
	store := newTestStore(t)
	if _, err := store.CreateActivationBatch("", "literatura", "1primaria", 1); err == nil {
		t.Fatal("empty batch name should fail")
	}
	if _, err := store.CreateActivationBatch("Lote", "no_existe", "1primaria", 1); err == nil {
		t.Fatal("unknown subject should fail")
	}
	if _, err := store.CreateActivationBatch("Lote", "literatura", "1primaria", 0); err == nil {
		t.Fatal("zero code count should fail")
	}
	if _, err := store.CreateActivationBatch("Lote", "literatura", "1primaria", 1001); err == nil {
		t.Fatal("excessive code count should fail")
	}
}
