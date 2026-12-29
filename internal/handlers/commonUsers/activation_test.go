package commonUsers

import (
	"frontend/database/models"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestSubjectActivationHandlerFlow(t *testing.T) {
	store := newClassHandlerStore(t)
	schools := testSchoolsByName(t, store)
	otero := schools["Otero Ediciones"]

	batch, err := store.CreateActivationBatch("Lote literatura", "literatura", "1primaria", 3)
	if err != nil {
		t.Fatal(err)
	}
	codes, err := store.ListActivationCodesByBatch(batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	musicBatch, err := store.CreateActivationBatch("Lote musica", "musica", "1primaria", 1)
	if err != nil {
		t.Fatal(err)
	}
	musicCodes, err := store.ListActivationCodesByBatch(musicBatch.ID)
	if err != nil {
		t.Fatal(err)
	}

	student := createClassTestUser(t, store, "actstudent", "student", []int{otero.ID}, []string{"1primaria"})
	second := createClassTestUser(t, store, "secondact", "student", []int{otero.ID}, []string{"1primaria"})
	third := createClassTestUser(t, store, "thirdact", "student", []int{otero.ID}, []string{"1primaria"})
	prof := createClassTestUser(t, store, "prof", "professor", []int{otero.ID}, []string{"1primaria"})

	activate := func(user *models.User, code, subject, next string) string {
		values := url.Values{"code": {code}}
		if subject != "" {
			values.Set("subject", subject)
		}
		if next != "" {
			values.Set("next", next)
		}
		rec := postForm(t, func(w http.ResponseWriter, r *http.Request) {
			HandleSubjectActivate(store, w, r, user)
		}, values)
		if rec.Code != http.StatusOK {
			t.Fatalf("activate returned %d: %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	if body := activate(student, "NOEXISTE", "", ""); !strings.Contains(body, "no existe") {
		t.Fatalf("expected not-found message, got: %s", body)
	}

	if body := activate(student, musicCodes[0].Code, "literatura", ""); !strings.Contains(body, "otra materia") {
		t.Fatalf("expected wrong-subject message, got: %s", body)
	}
	if musicCode, err := store.GetActivationCode(musicCodes[0].ID); err != nil || musicCode.State != models.ActivationStateValid {
		t.Fatalf("wrong-subject attempt consumed the code: %+v err=%v", musicCode, err)
	}

	body := activate(student, codes[0].Code, "literatura", "")
	if !strings.Contains(body, "Materia activada") {
		t.Fatalf("expected success modal, got: %s", body)
	}
	if ok, err := store.HasStudentSubject(student.Username, "literatura"); err != nil || !ok {
		t.Fatalf("subject not activated: ok=%v err=%v", ok, err)
	}
	if used, err := store.GetActivationCode(codes[0].ID); err != nil || used.State != models.ActivationStateUsed {
		t.Fatalf("code not marked used: %+v err=%v", used, err)
	}

	if body := activate(second, codes[0].Code, "literatura", ""); !strings.Contains(body, "ya fue utilizado") {
		t.Fatalf("expected already-used message, got: %s", body)
	}

	// An admin-invalidated code is rejected until made valid again.
	if err := store.SetActivationCodeState(codes[1].ID, models.ActivationStateInvalid); err != nil {
		t.Fatal(err)
	}
	if body := activate(second, codes[1].Code, "literatura", ""); !strings.Contains(body, "inválido") {
		t.Fatalf("expected invalid-code message, got: %s", body)
	}
	if err := store.SetActivationCodeState(codes[1].ID, models.ActivationStateValid); err != nil {
		t.Fatal(err)
	}

	if body := activate(student, codes[2].Code, "literatura", ""); !strings.Contains(body, "Ya tienes activada esa materia") {
		t.Fatalf("expected already-activated message, got: %s", body)
	}
	if code, err := store.GetActivationCode(codes[2].ID); err != nil || code.State != models.ActivationStateValid {
		t.Fatalf("already-activated attempt consumed a code: %+v err=%v", code, err)
	}

	next := "/42/asignaciones"
	values := url.Values{"code": {codes[2].Code}, "subject": {"literatura"}, "next": {next}}
	rec := postForm(t, func(w http.ResponseWriter, r *http.Request) {
		HandleSubjectActivate(store, w, r, third)
	}, values)
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Redirect") != next {
		t.Fatalf("expected redirect to %q, got code=%d redirect=%q", next, rec.Code, rec.Header().Get("HX-Redirect"))
	}

	rec = postForm(t, func(w http.ResponseWriter, r *http.Request) {
		HandleSubjectActivate(store, w, r, prof)
	}, url.Values{"code": {codes[2].Code}})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("professor should not use student activation, got %d", rec.Code)
	}
}
