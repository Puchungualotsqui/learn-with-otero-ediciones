package commonUsers

import (
	"errors"
	"frontend/database/models"
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
	"frontend/templates/components/subjectActivation"
	"net/http"
	"strings"
)

func HandleSubjectActivationModal(w http.ResponseWriter, r *http.Request, user *models.User) {
	if user.Role != "student" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	subjectActivation.ActivationModal("", "", "", "").Render(r.Context(), w)
}

func HandleSubjectActivationRequired(w http.ResponseWriter, r *http.Request, subject, nextURL string) {
	render.RenderWithLayout(
		w, r,
		subjectActivation.ActivationModal(subject, nextURL, "", ""),
		body.Home,
	)
}

func HandleSubjectActivate(store *sqlite.Store, w http.ResponseWriter, r *http.Request, user *models.User) {
	if user.Role != "student" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Error parsing form", http.StatusBadRequest)
		return
	}

	rawCode := strings.TrimSpace(r.FormValue("code"))
	requiredSubject := strings.TrimSpace(r.FormValue("subject"))
	nextURL := strings.TrimSpace(r.FormValue("next"))

	fail := func(message string) {
		subjectActivation.ActivationModal(requiredSubject, nextURL, message, rawCode).Render(r.Context(), w)
	}

	if rawCode == "" {
		fail("Ingresa el código de activación.")
		return
	}

	code, err := store.ActivateSubject(user.Username, rawCode, requiredSubject, user.SchoolNames(), user.Grades)
	if err != nil {
		switch {
		case errors.Is(err, sqlite.ErrActivationCodeNotFound):
			fail("El código de activación no existe.")
		case errors.Is(err, sqlite.ErrActivationCodeInvalid):
			fail("El código de activación está inválido.")
		case errors.Is(err, sqlite.ErrActivationCodeUsed):
			fail("El código de activación ya fue utilizado.")
		case errors.Is(err, sqlite.ErrActivationCodeWrongSubject):
			fail("El código de activación pertenece a otra materia.")
		case errors.Is(err, sqlite.ErrActivationCodeWrongGrade):
			fail("El código de activación pertenece a otro curso.")
		case errors.Is(err, sqlite.ErrSubjectAlreadyActivated):
			fail("Ya tienes activada esa materia.")
		default:
			telemetry.Error(r.Context(), "subject.activate.failed", err,
				"username", user.Username, "subject", requiredSubject)
			fail("No se pudo activar la materia. Intenta de nuevo.")
		}
		return
	}

	telemetry.Event(r.Context(), "subject.activated",
		"username", user.Username,
		"subject", code.Subject,
	)

	// A student who activates a materia without an existing class still needs a
	// way to reach the editorial resources. Create (or reuse) a lightweight
	// fallback "class" containing only resources for the subject/grade.
	grade := ""
	if batch, err := store.GetActivationBatch(code.BatchID); err == nil {
		grade = batch.Grade
	}
	if grade == "" && len(user.Grades) > 0 {
		grade = user.Grades[0]
	}
	if grade == "" {
		grade = "1primaria"
	}
	if _, err := store.EnsureSubjectFallbackClass(user.Username, code.Subject, grade); err != nil {
		telemetry.Error(r.Context(), "subject.fallback_class_failed", err,
			"username", user.Username, "subject", code.Subject, "grade", grade)
	}

	if safeNextURL(nextURL) {
		w.Header().Set("HX-Redirect", nextURL)
		w.WriteHeader(http.StatusOK)
		return
	}

	subjectActivation.ActivationSuccessModal(code.Subject).Render(r.Context(), w)
}

func safeNextURL(value string) bool {
	if value == "" || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") {
		return false
	}
	return !strings.ContainsAny(value, "\r\n")
}
