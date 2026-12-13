package router

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	authutil "frontend/auth"
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
)

// accountChangeCodeTTL is how long a settings verification code stays valid.
const accountChangeCodeTTL = 15 * time.Minute

// settingsChangeLabels maps each change purpose to the phrase used in the email.
var settingsChangeLabels = map[string]string{
	sqlite.AccountPurposeName:     "tu nombre",
	sqlite.AccountPurposePassword: "tu contraseña",
	sqlite.AccountPurposeSchool:   "tu colegio",
	sqlite.AccountPurposeGrade:    "tu grado",
}

func (r *Router) handleSettingsGet(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	schools, err := r.store.ListSchools()
	if err != nil {
		telemetry.Error(req.Context(), "settings.schools_failed", err, "username", auth.User.Username)
		http.Error(w, "No se pudieron cargar los colegios", http.StatusInternalServerError)
		return
	}
	notice := settingsUpdatedNotice(req.URL.Query().Get("updated"))
	render.RenderWithLayout(w, req, body.Settings(auth.User, schools, notice), body.Home)
}

func (r *Router) handleSettingsName(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	code := strings.TrimSpace(req.FormValue("code"))

	firstName := strings.TrimSpace(req.FormValue("first_name"))
	firstLastName := strings.TrimSpace(req.FormValue("first_last_name"))
	if firstName == "" || firstLastName == "" {
		writeSettingsMessage(w, "Completa al menos el primer nombre y el primer apellido.")
		return
	}
	if !isSixDigitCode(code) {
		writeSettingsMessage(w, "Ingresa el código de 6 dígitos.")
		return
	}

	if !r.checkSettingsCode(w, req, auth.User.Username, sqlite.AccountPurposeName, code) {
		return
	}

	err := r.store.UpdateUserNames(
		auth.User.Username,
		firstName,
		req.FormValue("second_name"),
		firstLastName,
		req.FormValue("second_last_name"),
	)
	if err != nil {
		telemetry.Event(req.Context(), "settings.name_failed", "username", auth.User.Username)
		writeSettingsMessage(w, "No se pudieron actualizar los datos. Intenta de nuevo.")
		return
	}
	_ = r.store.ClearAccountCode(auth.User.Username, sqlite.AccountPurposeName)
	r.limiter.success("settings-send|" + sqlite.AccountPurposeName + "|" + auth.User.Username + "|" + clientIP(req, r.opts.TrustProxy))
	telemetry.Event(req.Context(), "settings.name_updated", "username", auth.User.Username)
	redirectAuth(w, req, "/settings?updated=name")
}

func (r *Router) handleSettingsCodeName(w http.ResponseWriter, req *http.Request) {
	r.sendSettingsCode(w, req, sqlite.AccountPurposeName)
}

func (r *Router) handleSettingsCodePassword(w http.ResponseWriter, req *http.Request) {
	r.sendSettingsCode(w, req, sqlite.AccountPurposePassword)
}

func (r *Router) handleSettingsCodeSchool(w http.ResponseWriter, req *http.Request) {
	r.sendSettingsCode(w, req, sqlite.AccountPurposeSchool)
}

func (r *Router) handleSettingsCodeGrade(w http.ResponseWriter, req *http.Request) {
	r.sendSettingsCode(w, req, sqlite.AccountPurposeGrade)
}

func (r *Router) sendSettingsCode(w http.ResponseWriter, req *http.Request, purpose string) {
	auth := authFrom(req)
	label, ok := settingsChangeLabels[purpose]
	if !ok || (auth.User.Role == "admin" && (purpose == sqlite.AccountPurposeSchool || purpose == sqlite.AccountPurposeGrade)) {
		writeSettingsMessage(w, "Solicitud inválida")
		return
	}

	ip := clientIP(req, r.opts.TrustProxy)
	sendKey := "settings-send|" + purpose + "|" + auth.User.Username + "|" + ip
	if allowed, retryAfter := r.limiter.allow(sendKey); !allowed {
		telemetry.Event(req.Context(), "settings.code_rate_limited", "username", auth.User.Username, "purpose", purpose, "retry_after_seconds", int(retryAfter/time.Second)+1)
		writeSettingsMessage(w, "Demasiados intentos. Intenta de nuevo más tarde.")
		return
	}

	_, expiresAt, err := r.store.GetAccountCode(auth.User.Username, purpose)
	if err != nil {
		telemetry.Error(req.Context(), "settings.code_lookup_failed", err, "username", auth.User.Username)
		writeSettingsMessage(w, "No se pudo generar el código. Intenta de nuevo.")
		return
	}
	if wait := cooldownRemaining(expiresAt, accountChangeCodeTTL, codeResendCooldown); wait > 0 {
		setResendCooldown(w, wait)
		writeSettingsMessage(w, fmt.Sprintf("Espera %d segundos antes de solicitar otro código.", wait))
		return
	}

	code, err := generateVerificationCode()
	if err != nil {
		telemetry.Error(req.Context(), "settings.code_generate_failed", err, "username", auth.User.Username)
		writeSettingsMessage(w, "No se pudo generar el código. Intenta de nuevo.")
		return
	}
	codeHash, err := authutil.HashPassword(code)
	if err != nil {
		telemetry.Error(req.Context(), "settings.code_hash_failed", err, "username", auth.User.Username)
		writeSettingsMessage(w, "No se pudo generar el código. Intenta de nuevo.")
		return
	}
	if err := r.store.SetAccountCode(auth.User.Username, purpose, codeHash, time.Now().UTC().Add(accountChangeCodeTTL)); err != nil {
		telemetry.Error(req.Context(), "settings.code_store_failed", err, "username", auth.User.Username)
		writeSettingsMessage(w, "No se pudo generar el código. Intenta de nuevo.")
		return
	}

	r.limiter.failure(sendKey)
	if err := r.mailer.SendAccountChangeEmail(auth.User.Email, auth.User.FullName(), label, code); err != nil {
		telemetry.Error(req.Context(), "settings.code_email_failed", err, "username", auth.User.Username)
		// Let the user retry immediately when the email could not be sent.
		_ = r.store.ClearAccountCode(auth.User.Username, purpose)
		writeSettingsMessage(w, "No se pudo enviar el correo. Intenta de nuevo más tarde.")
		return
	}

	setResendCooldown(w, int(codeResendCooldown/time.Second))
	telemetry.Event(req.Context(), "settings.code_sent", "username", auth.User.Username, "purpose", purpose)
	writeSettingsSuccess(w, "Te enviamos un código a tu correo.")
}

func (r *Router) handleSettingsPassword(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	code := strings.TrimSpace(req.FormValue("code"))
	password := req.FormValue("password")

	if !isSixDigitCode(code) {
		writeSettingsMessage(w, "Ingresa el código de 6 dígitos.")
		return
	}
	if len([]rune(password)) < minimumPasswordLen {
		writeSettingsMessage(w, fmt.Sprintf("La contraseña debe tener al menos %d caracteres.", minimumPasswordLen))
		return
	}
	if password != req.FormValue("password_confirm") {
		writeSettingsMessage(w, "Las contraseñas no coinciden.")
		return
	}

	if !r.checkSettingsCode(w, req, auth.User.Username, sqlite.AccountPurposePassword, code) {
		return
	}

	if err := r.store.UpdatePassword(auth.User.Username, password, sessionIDFromRequest(req)); err != nil {
		telemetry.Error(req.Context(), "settings.password_update_failed", err, "username", auth.User.Username)
		writeSettingsMessage(w, "No se pudo actualizar la contraseña. Intenta de nuevo.")
		return
	}
	_ = r.store.ClearAccountCode(auth.User.Username, sqlite.AccountPurposePassword)
	r.limiter.success("settings-send|" + sqlite.AccountPurposePassword + "|" + auth.User.Username + "|" + clientIP(req, r.opts.TrustProxy))
	telemetry.Event(req.Context(), "settings.password_updated", "username", auth.User.Username)
	redirectAuth(w, req, "/settings?updated=password")
}

func (r *Router) handleSettingsSchool(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	if auth.User.Role != "student" && auth.User.Role != "professor" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}

	code := strings.TrimSpace(req.FormValue("code"))
	if !isSixDigitCode(code) {
		writeSettingsMessage(w, "Ingresa el código de 6 dígitos.")
		return
	}

	var schoolIDs []int
	if auth.User.Role == "student" {
		schoolID, err := parsePositiveInt(req.FormValue("school_id"))
		if err != nil {
			writeSettingsMessage(w, "Selecciona un colegio.")
			return
		}
		schoolIDs = []int{schoolID}
	} else {
		schoolIDs = parsePositiveInts(req.Form["school_ids"])
		if len(schoolIDs) == 0 {
			writeSettingsMessage(w, "Selecciona al menos un colegio.")
			return
		}
	}

	if !r.checkSettingsCode(w, req, auth.User.Username, sqlite.AccountPurposeSchool, code) {
		return
	}

	if err := r.store.UpdateUserSchools(auth.User.Username, schoolIDs); err != nil {
		if errors.Is(err, sqlite.ErrProfileInvalid) {
			writeSettingsMessage(w, "Revisa el colegio seleccionado.")
		} else {
			telemetry.Error(req.Context(), "settings.school_update_failed", err, "username", auth.User.Username)
			writeSettingsMessage(w, "No se pudo actualizar el colegio. Intenta de nuevo.")
		}
		return
	}
	_ = r.store.ClearAccountCode(auth.User.Username, sqlite.AccountPurposeSchool)
	r.limiter.success("settings-send|" + sqlite.AccountPurposeSchool + "|" + auth.User.Username + "|" + clientIP(req, r.opts.TrustProxy))
	telemetry.Event(req.Context(), "settings.school_updated", "username", auth.User.Username)
	redirectAuth(w, req, "/settings?updated=school")
}

func (r *Router) handleSettingsGrade(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	if auth.User.Role != "student" && auth.User.Role != "professor" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}

	code := strings.TrimSpace(req.FormValue("code"))
	if !isSixDigitCode(code) {
		writeSettingsMessage(w, "Ingresa el código de 6 dígitos.")
		return
	}

	var grades []string
	if auth.User.Role == "student" {
		grade := strings.TrimSpace(req.FormValue("grade"))
		if grade == "" {
			writeSettingsMessage(w, "Selecciona un grado.")
			return
		}
		grades = []string{grade}
	} else {
		grades = req.Form["grades"]
		if len(grades) == 0 {
			writeSettingsMessage(w, "Selecciona al menos un grado.")
			return
		}
	}

	if !r.checkSettingsCode(w, req, auth.User.Username, sqlite.AccountPurposeGrade, code) {
		return
	}

	if err := r.store.UpdateUserGrades(auth.User.Username, grades); err != nil {
		if errors.Is(err, sqlite.ErrProfileInvalid) {
			writeSettingsMessage(w, "Revisa el grado seleccionado.")
		} else {
			telemetry.Error(req.Context(), "settings.grade_update_failed", err, "username", auth.User.Username)
			writeSettingsMessage(w, "No se pudo actualizar el grado. Intenta de nuevo.")
		}
		return
	}
	_ = r.store.ClearAccountCode(auth.User.Username, sqlite.AccountPurposeGrade)
	r.limiter.success("settings-send|" + sqlite.AccountPurposeGrade + "|" + auth.User.Username + "|" + clientIP(req, r.opts.TrustProxy))
	telemetry.Event(req.Context(), "settings.grade_updated", "username", auth.User.Username)
	redirectAuth(w, req, "/settings?updated=grade")
}

// checkSettingsCode enforces the per-purpose rate limit and verifies the code.
// It writes the appropriate error message and returns false when it fails.
func (r *Router) checkSettingsCode(w http.ResponseWriter, req *http.Request, username, purpose, code string) bool {
	ip := clientIP(req, r.opts.TrustProxy)
	checkKey := "settings-check|" + purpose + "|" + username + "|" + ip
	if allowed, retryAfter := r.limiter.allow(checkKey); !allowed {
		telemetry.Event(req.Context(), "settings.code_check_rate_limited", "username", username, "purpose", purpose, "retry_after_seconds", int(retryAfter/time.Second)+1)
		writeSettingsMessage(w, "Demasiados intentos. Intenta de nuevo más tarde.")
		return false
	}
	if !r.settingsCodeMatches(username, purpose, code) {
		r.limiter.failure(checkKey)
		writeSettingsMessage(w, "Código incorrecto o vencido.")
		return false
	}
	r.limiter.success(checkKey)
	return true
}

func (r *Router) settingsCodeMatches(username, purpose, code string) bool {
	codeHash, expiresAt, err := r.store.GetAccountCode(username, purpose)
	if err != nil {
		return false
	}
	return codeMatches(codeHash, expiresAt, code)
}

func sessionIDFromRequest(req *http.Request) string {
	if cookie, err := req.Cookie("session_id"); err == nil {
		return cookie.Value
	}
	return ""
}

func settingsUpdatedNotice(updated string) string {
	switch updated {
	case "name":
		return "Datos personales actualizados."
	case "password":
		return "Contraseña actualizada."
	case "school":
		return "Colegio actualizado."
	case "grade":
		return "Grado actualizado."
	default:
		return ""
	}
}

func writeSettingsMessage(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<p class="text-sm text-red-600">%s</p>`, html.EscapeString(message))
}

func writeSettingsSuccess(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<p class="text-sm text-green-600">%s</p>`, html.EscapeString(message))
}
