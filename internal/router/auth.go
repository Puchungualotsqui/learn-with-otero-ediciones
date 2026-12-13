package router

import (
	"crypto/rand"
	"errors"
	"fmt"
	"html"
	"math/big"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"frontend/auth"
	"frontend/database/models"
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
)

const (
	verificationCodeTTL = 30 * time.Minute
	passwordResetTTL    = 30 * time.Minute
	codeResendCooldown  = 2 * time.Minute
	minimumPasswordLen  = 8

	// adminUsername is the single account that may sign in with a bare
	// username instead of an email address.
	adminUsername = "admin"
)

type registrationForm struct {
	Email          string
	FirstName      string
	SecondName     string
	FirstLastName  string
	SecondLastName string
	PhoneNumber    string
	Role           string
	Password       string
	SchoolIDs      []int
	Grades         []string
}

func (r *Router) handleLoginGet(w http.ResponseWriter, req *http.Request) {
	notice := ""
	if req.URL.Query().Get("reset") == "1" {
		notice = "Tu contraseña fue actualizada. Ingresa con tu nueva contraseña."
	}
	render.RenderWithLayout(w, req, body.Auth(notice))
}

func (r *Router) handleLoginPost(w http.ResponseWriter, req *http.Request) {
	identifier := strings.TrimSpace(req.FormValue("email"))
	password := req.FormValue("password")

	// Normal sign-in is by email. The single exception is the admin account,
	// which may also sign in with the bare username "admin".
	email, emailOK := normalizeEmail(identifier)
	adminLogin := !emailOK && isAdminLoginIdentifier(identifier)
	if !emailOK && !adminLogin {
		auth.CheckDummyPassword(password)
		writeAuthMessage(w, "Correo o contraseña incorrectos")
		return
	}

	logIdentifier := strings.ToLower(identifier)
	limiterKey := "login|" + logIdentifier + "|" + clientIP(req, r.opts.TrustProxy)
	if allowed, retryAfter := r.limiter.allow(limiterKey); !allowed {
		retrySeconds := int(retryAfter/time.Second) + 1
		telemetry.Event(req.Context(), "login.rate_limited",
			"identifier", logIdentifier,
			"retry_after_seconds", retrySeconds,
		)
		writeAuthMessage(w, "Demasiados intentos. Intenta de nuevo más tarde.")
		return
	}

	user, err := r.lookupLoginUser(email, adminLogin)
	if err != nil {
		r.limiter.failure(limiterKey)
		auth.CheckDummyPassword(password)
		telemetry.Event(req.Context(), "login.failed", "identifier", logIdentifier, "reason", "user_not_found")
		writeAuthMessage(w, "Correo o contraseña incorrectos")
		return
	}

	if !auth.CheckPassword(user.PasswordHashed, password) {
		r.limiter.failure(limiterKey)
		telemetry.Event(req.Context(), "login.failed", "identifier", logIdentifier, "reason", "bad_password")
		writeAuthMessage(w, "Correo o contraseña incorrectos")
		return
	}

	if !user.EmailVerified {
		telemetry.Event(req.Context(), "login.blocked_unverified", "username", user.Username)
		verifyURL := "/verify?email=" + url.QueryEscape(user.Email)
		writeAuthHTML(w, fmt.Sprintf(
			`Tu correo aún no está verificado. <a href="%s" class="font-medium underline">Ingresa el código de verificación</a>.`,
			html.EscapeString(verifyURL),
		))
		return
	}

	r.limiter.success(limiterKey)
	if err := r.startSession(w, req, user); err != nil {
		telemetry.Error(req.Context(), "login.session_failed", err, "username", user.Username)
		http.Error(w, "Error creando sesión", http.StatusInternalServerError)
		return
	}

	telemetry.Event(req.Context(), "login.success", "username", user.Username, "role", user.Role)
	redirectAuth(w, req, "/")
}

func (r *Router) handleLogout(w http.ResponseWriter, req *http.Request) {
	cookie, err := req.Cookie("session_id")
	if err == nil {
		if username, lookupErr := r.store.GetUserFromSession(cookie.Value); lookupErr == nil {
			if user, userErr := r.store.GetUser(username); userErr == nil {
				telemetry.SetActor(req.Context(), user.Username, user.Role)
			}
			telemetry.Event(req.Context(), "logout", "username", username)
		}
		_ = r.store.DeleteSession(cookie.Value)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session_id",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   r.opts.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})

	w.Header().Set("HX-Redirect", "/login")
	w.WriteHeader(http.StatusOK)
}

func (r *Router) handleRegisterGet(w http.ResponseWriter, req *http.Request) {
	r.renderRegisterPage(w, req, "")
}

func (r *Router) handleRegisterPost(w http.ResponseWriter, req *http.Request) {
	form, err := parseRegistrationForm(req)
	if err != nil {
		r.renderRegisterError(w, req, err.Error())
		return
	}

	email, ok := normalizeEmail(form.Email)
	if !ok {
		r.renderRegisterError(w, req, "Ingresa un correo electrónico válido")
		return
	}
	if len([]rune(form.Password)) < minimumPasswordLen {
		r.renderRegisterError(w, req, fmt.Sprintf("La contraseña debe tener al menos %d caracteres", minimumPasswordLen))
		return
	}
	if form.Password != req.FormValue("password_confirm") {
		r.renderRegisterError(w, req, "Las contraseñas no coinciden")
		return
	}

	// A registration may be submitted more than once (double click, browser or
	// proxy retry). If a pending account already has a fresh code, reuse it
	// instead of sending a second email with a different code.
	if existing, lookupErr := r.store.GetUserByEmail(email); lookupErr == nil && !existing.EmailVerified {
		if wait := cooldownRemaining(existing.VerificationExpiresAt, verificationCodeTTL, codeResendCooldown); wait > 0 {
			telemetry.Event(req.Context(), "register.duplicate_pending", "username", existing.Username)
			redirectAuth(w, req, "/verify?email="+url.QueryEscape(email))
			return
		}
	}

	sendKey := "verification-send|" + email + "|" + clientIP(req, r.opts.TrustProxy)
	if allowed, retryAfter := r.limiter.allow(sendKey); !allowed {
		telemetry.Event(req.Context(), "register.rate_limited", "retry_after_seconds", int(retryAfter/time.Second)+1)
		r.renderRegisterError(w, req, "Demasiados intentos. Intenta de nuevo más tarde.")
		return
	}

	code, err := generateVerificationCode()
	if err != nil {
		telemetry.Error(req.Context(), "register.code_failed", err)
		r.renderRegisterError(w, req, "No se pudo generar el código de verificación")
		return
	}
	codeHash, err := auth.HashPassword(code)
	if err != nil {
		telemetry.Error(req.Context(), "register.code_hash_failed", err)
		r.renderRegisterError(w, req, "No se pudo generar el código de verificación")
		return
	}

	fullName := models.JoinFullName(form.FirstName, form.SecondName, form.FirstLastName, form.SecondLastName)
	user, err := r.store.RegisterPendingUser(sqlite.RegistrationInput{
		NewUser: sqlite.NewUser{
			PlainPassword:  form.Password,
			FirstName:      form.FirstName,
			SecondName:     form.SecondName,
			FirstLastName:  form.FirstLastName,
			SecondLastName: form.SecondLastName,
			Role:           form.Role,
			PhoneNumber:    form.PhoneNumber,
			Email:          email,
			SchoolIDs:      form.SchoolIDs,
			Grades:         form.Grades,
		},
		VerificationCodeHash:  codeHash,
		VerificationExpiresAt: time.Now().UTC().Add(verificationCodeTTL),
	})
	if err != nil {
		switch {
		case errors.Is(err, sqlite.ErrEmailInUse):
			r.renderRegisterError(w, req, "Ese correo ya está registrado. Inicia sesión o restablece tu contraseña.")
		case errors.Is(err, sqlite.ErrProfileInvalid):
			r.renderRegisterError(w, req, "Revisa el colegio y el grado seleccionados")
		default:
			telemetry.Error(req.Context(), "register.failed", err, "role", form.Role)
			r.renderRegisterError(w, req, "No se pudo completar el registro. Intenta de nuevo.")
		}
		return
	}

	r.limiter.failure(sendKey)
	if err := r.mailer.SendVerificationEmail(email, fullName, code); err != nil {
		telemetry.Error(req.Context(), "register.verification_email_failed", err, "username", user.Username)
		// Let the user resend immediately when the first email could not be sent.
		_ = r.store.SetVerificationCode(user.Username, "", time.Time{})
	} else {
		telemetry.Event(req.Context(), "register.verification_sent", "username", user.Username)
	}
	telemetry.Event(req.Context(), "register.pending", "username", user.Username, "role", user.Role)

	redirectAuth(w, req, "/verify?email="+url.QueryEscape(email))
}

func (r *Router) handleVerifyGet(w http.ResponseWriter, req *http.Request) {
	email := strings.TrimSpace(req.URL.Query().Get("email"))
	render.RenderWithLayout(w, req, body.Verify(email, "", r.verificationResendCooldown(email)))
}

func (r *Router) handleVerifyPost(w http.ResponseWriter, req *http.Request) {
	email, ok := normalizeEmail(req.FormValue("email"))
	code := strings.TrimSpace(req.FormValue("code"))
	if !ok || !isSixDigitCode(code) {
		r.renderVerifyError(w, req, email, "Ingresa el código de 6 dígitos")
		return
	}

	checkKey := "verification-check|" + email + "|" + clientIP(req, r.opts.TrustProxy)
	if allowed, retryAfter := r.limiter.allow(checkKey); !allowed {
		telemetry.Event(req.Context(), "verification.rate_limited", "retry_after_seconds", int(retryAfter/time.Second)+1)
		r.renderVerifyError(w, req, email, "Demasiados intentos. Intenta de nuevo más tarde.")
		return
	}

	user, err := r.store.GetUserByEmail(email)
	if err != nil {
		r.limiter.failure(checkKey)
		r.renderVerifyError(w, req, email, "Código incorrecto o vencido")
		return
	}
	if user.EmailVerified {
		r.renderVerifyError(w, req, email, "Este correo ya está verificado. Puedes iniciar sesión.")
		return
	}
	if !codeMatches(user.VerificationCodeHash, user.VerificationExpiresAt, code) {
		r.limiter.failure(checkKey)
		telemetry.Event(req.Context(), "verification.failed", "username", user.Username)
		r.renderVerifyError(w, req, email, "Código incorrecto o vencido")
		return
	}

	if err := r.store.MarkEmailVerified(user.Username); err != nil {
		telemetry.Error(req.Context(), "verification.mark_failed", err, "username", user.Username)
		r.renderVerifyError(w, req, email, "No se pudo verificar el correo. Intenta de nuevo.")
		return
	}
	r.limiter.success(checkKey)
	r.limiter.success("verification-send|" + email + "|" + clientIP(req, r.opts.TrustProxy))
	telemetry.Event(req.Context(), "verification.success", "username", user.Username)

	user.EmailVerified = true
	if err := r.startSession(w, req, user); err != nil {
		telemetry.Error(req.Context(), "verification.session_failed", err, "username", user.Username)
		http.Error(w, "Error creando sesión", http.StatusInternalServerError)
		return
	}
	redirectAuth(w, req, "/")
}

func (r *Router) handleVerifyResend(w http.ResponseWriter, req *http.Request) {
	email, ok := normalizeEmail(req.FormValue("email"))
	if !ok {
		r.renderVerifyError(w, req, email, "Ingresa un correo electrónico válido")
		return
	}

	sendKey := "verification-send|" + email + "|" + clientIP(req, r.opts.TrustProxy)
	if allowed, retryAfter := r.limiter.allow(sendKey); !allowed {
		telemetry.Event(req.Context(), "verification.resend_rate_limited", "retry_after_seconds", int(retryAfter/time.Second)+1)
		r.renderVerifyError(w, req, email, "Demasiados intentos. Intenta de nuevo más tarde.")
		return
	}

	user, err := r.store.GetUserByEmail(email)
	if err != nil || user.EmailVerified {
		r.limiter.failure(sendKey)
		// Do not reveal whether an account exists.
		writeAuthSuccess(w, "Si el correo corresponde a una cuenta pendiente, enviamos un nuevo código.")
		return
	}

	if wait := cooldownRemaining(user.VerificationExpiresAt, verificationCodeTTL, codeResendCooldown); wait > 0 {
		setResendCooldown(w, wait)
		writeAuthSuccess(w, fmt.Sprintf("Espera %d segundos antes de solicitar otro código.", wait))
		return
	}

	code, err := generateVerificationCode()
	if err != nil {
		telemetry.Error(req.Context(), "verification.resend_code_failed", err, "username", user.Username)
		r.renderVerifyError(w, req, email, "No se pudo generar un nuevo código")
		return
	}
	codeHash, err := auth.HashPassword(code)
	if err != nil {
		telemetry.Error(req.Context(), "verification.resend_hash_failed", err, "username", user.Username)
		r.renderVerifyError(w, req, email, "No se pudo generar un nuevo código")
		return
	}
	if err := r.store.SetVerificationCode(user.Username, codeHash, time.Now().UTC().Add(verificationCodeTTL)); err != nil {
		telemetry.Error(req.Context(), "verification.resend_store_failed", err, "username", user.Username)
		r.renderVerifyError(w, req, email, "No se pudo generar un nuevo código")
		return
	}

	r.limiter.failure(sendKey)
	if err := r.mailer.SendVerificationEmail(user.Email, user.FullName(), code); err != nil {
		telemetry.Error(req.Context(), "verification.resend_email_failed", err, "username", user.Username)
		// Keep the cooldown from blocking a retry after a failed send.
		_ = r.store.SetVerificationCode(user.Username, "", time.Time{})
		writeAuthMessage(w, "No se pudo enviar el correo. Intenta de nuevo más tarde.")
		return
	}
	setResendCooldown(w, int(codeResendCooldown/time.Second))
	telemetry.Event(req.Context(), "verification.resent", "username", user.Username)
	writeAuthSuccess(w, "Te enviamos un nuevo código de verificación.")
}

func (r *Router) handleForgotPasswordGet(w http.ResponseWriter, req *http.Request) {
	render.RenderWithLayout(w, req, body.ForgotPassword(""))
}

func (r *Router) handleForgotPasswordPost(w http.ResponseWriter, req *http.Request) {
	email, ok := normalizeEmail(req.FormValue("email"))
	if !ok {
		writeAuthMessage(w, "Ingresa un correo electrónico válido")
		return
	}

	sendKey := "reset-send|" + email + "|" + clientIP(req, r.opts.TrustProxy)
	if allowed, retryAfter := r.limiter.allow(sendKey); !allowed {
		telemetry.Event(req.Context(), "password_reset.rate_limited", "retry_after_seconds", int(retryAfter/time.Second)+1)
		writeAuthMessage(w, "Demasiados intentos. Intenta de nuevo más tarde.")
		return
	}

	user, err := r.store.GetUserByEmail(email)
	found := err == nil && user.EmailVerified
	sent := false

	if found {
		if wait := cooldownRemaining(user.ResetExpiresAt, passwordResetTTL, codeResendCooldown); wait > 0 {
			r.limiter.failure(sendKey)
			setResendCooldown(w, wait)
			writeAuthSuccess(w, "Si el correo está registrado, recibirás un código para restablecer tu contraseña.")
			return
		}

		code, codeErr := generateVerificationCode()
		if codeErr == nil {
			if codeHash, hashErr := auth.HashPassword(code); hashErr == nil {
				if storeErr := r.store.SetPasswordResetCode(user.Username, codeHash, time.Now().UTC().Add(passwordResetTTL)); storeErr == nil {
					if mailErr := r.mailer.SendPasswordResetEmail(user.Email, user.FullName(), code); mailErr != nil {
						telemetry.Error(req.Context(), "password_reset.email_failed", mailErr, "username", user.Username)
						// Allow an immediate retry when the email could not be sent.
						_ = r.store.SetPasswordResetCode(user.Username, "", time.Time{})
					} else {
						sent = true
						telemetry.Event(req.Context(), "password_reset.code_sent", "username", user.Username)
					}
				} else {
					telemetry.Error(req.Context(), "password_reset.store_failed", storeErr, "username", user.Username)
				}
			} else {
				telemetry.Error(req.Context(), "password_reset.hash_failed", hashErr, "username", user.Username)
			}
		} else {
			telemetry.Error(req.Context(), "password_reset.code_failed", codeErr, "username", user.Username)
		}
	}

	r.limiter.failure(sendKey)
	if sent {
		setResendCooldown(w, int(codeResendCooldown/time.Second))
	}
	writeAuthSuccess(w, "Si el correo está registrado, recibirás un código para restablecer tu contraseña.")
}

func (r *Router) handleResetPasswordGet(w http.ResponseWriter, req *http.Request) {
	email := strings.TrimSpace(req.URL.Query().Get("email"))
	render.RenderWithLayout(w, req, body.ResetPassword(email, "", r.resetResendCooldown(email)))
}

func (r *Router) handleResetPasswordPost(w http.ResponseWriter, req *http.Request) {
	email, ok := normalizeEmail(req.FormValue("email"))
	code := strings.TrimSpace(req.FormValue("code"))
	password := req.FormValue("password")

	if !ok || !isSixDigitCode(code) {
		r.renderResetError(w, req, email, "Ingresa el código de 6 dígitos")
		return
	}
	if len([]rune(password)) < minimumPasswordLen {
		r.renderResetError(w, req, email, fmt.Sprintf("La contraseña debe tener al menos %d caracteres", minimumPasswordLen))
		return
	}
	if password != req.FormValue("password_confirm") {
		r.renderResetError(w, req, email, "Las contraseñas no coinciden")
		return
	}

	checkKey := "reset-check|" + email + "|" + clientIP(req, r.opts.TrustProxy)
	if allowed, retryAfter := r.limiter.allow(checkKey); !allowed {
		telemetry.Event(req.Context(), "password_reset.check_rate_limited", "retry_after_seconds", int(retryAfter/time.Second)+1)
		r.renderResetError(w, req, email, "Demasiados intentos. Intenta de nuevo más tarde.")
		return
	}

	user, err := r.store.GetUserByEmail(email)
	if err != nil || !user.EmailVerified || !codeMatches(user.ResetCodeHash, user.ResetExpiresAt, code) {
		r.limiter.failure(checkKey)
		telemetry.Event(req.Context(), "password_reset.failed", "email", email)
		r.renderResetError(w, req, email, "Código incorrecto o vencido")
		return
	}

	if err := r.store.ResetPassword(user.Username, password); err != nil {
		telemetry.Error(req.Context(), "password_reset.failed", err, "username", user.Username)
		r.renderResetError(w, req, email, "No se pudo actualizar la contraseña. Intenta de nuevo.")
		return
	}

	r.limiter.success(checkKey)
	r.limiter.success("reset-send|" + email + "|" + clientIP(req, r.opts.TrustProxy))
	telemetry.Event(req.Context(), "password_reset.success", "username", user.Username)
	redirectAuth(w, req, "/login?reset=1")
}

func parseRegistrationForm(req *http.Request) (registrationForm, error) {
	if err := req.ParseForm(); err != nil {
		return registrationForm{}, fmt.Errorf("No se pudo leer el formulario")
	}

	role := strings.TrimSpace(req.FormValue("role"))
	if role != "student" && role != "professor" {
		return registrationForm{}, fmt.Errorf("Selecciona si eres estudiante o profesor")
	}

	form := registrationForm{
		Email:          strings.TrimSpace(req.FormValue("email")),
		FirstName:      strings.TrimSpace(req.FormValue("first_name")),
		SecondName:     strings.TrimSpace(req.FormValue("second_name")),
		FirstLastName:  strings.TrimSpace(req.FormValue("first_last_name")),
		SecondLastName: strings.TrimSpace(req.FormValue("second_last_name")),
		PhoneNumber:    strings.TrimSpace(req.FormValue("phone")),
		Role:           role,
		Password:       req.FormValue("password"),
	}

	if form.Email == "" || form.FirstName == "" || form.FirstLastName == "" || form.SecondLastName == "" || form.PhoneNumber == "" {
		return registrationForm{}, fmt.Errorf("Completa el correo, el teléfono y todos los nombres y apellidos obligatorios")
	}

	if role == "student" {
		schoolID, err := parsePositiveInt(req.FormValue("school_id"))
		if err != nil {
			return registrationForm{}, fmt.Errorf("Selecciona un colegio")
		}
		grade := strings.TrimSpace(req.FormValue("grade"))
		if grade == "" {
			return registrationForm{}, fmt.Errorf("Selecciona un grado")
		}
		form.SchoolIDs = []int{schoolID}
		form.Grades = []string{grade}
	} else {
		form.SchoolIDs = parsePositiveInts(req.Form["school_ids"])
		form.Grades = req.Form["grades"]
		if len(form.SchoolIDs) == 0 {
			return registrationForm{}, fmt.Errorf("Selecciona al menos un colegio")
		}
		if len(form.Grades) == 0 {
			return registrationForm{}, fmt.Errorf("Selecciona al menos un grado")
		}
	}

	return form, nil
}

func parsePositiveInt(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, fmt.Errorf("missing value")
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("invalid value")
	}
	return parsed, nil
}

func parsePositiveInts(values []string) []int {
	result := make([]int, 0, len(values))
	for _, value := range values {
		if parsed, err := parsePositiveInt(value); err == nil {
			result = append(result, parsed)
		}
	}
	return result
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		return "", false
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		return "", false
	}
	return email, true
}

// isAdminLoginIdentifier reports whether the login input is the bare admin
// username, which is allowed as an alternative to the admin email address.
func isAdminLoginIdentifier(identifier string) bool {
	return strings.EqualFold(strings.TrimSpace(identifier), adminUsername)
}

// lookupLoginUser resolves the account for a login attempt. Email logins use
// the email address; the admin exception looks up the internal admin username
// and only accepts a real admin account.
func (r *Router) lookupLoginUser(email string, adminLogin bool) (*models.User, error) {
	if !adminLogin {
		return r.store.GetUserByEmail(email)
	}
	user, err := r.store.GetUser(adminUsername)
	if err != nil {
		return nil, err
	}
	if user.Role != "admin" {
		return nil, errors.New("login: admin username does not resolve to an admin account")
	}
	return user, nil
}

func isSixDigitCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func generateVerificationCode() (string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", value.Int64()), nil
}

func codeMatches(hash, expiresAt, code string) bool {
	if hash == "" || expiresAt == "" {
		return false
	}
	expires, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil || time.Now().UTC().After(expires) {
		return false
	}
	return auth.CheckPassword(hash, code)
}

func (r *Router) startSession(w http.ResponseWriter, req *http.Request, user *models.User) error {
	sessionID, err := r.store.GenerateSession(user.Username)
	if err != nil {
		return err
	}
	telemetry.SetActor(req.Context(), user.Username, user.Role)
	http.SetCookie(w, &http.Cookie{
		Name:     "session_id",
		Value:    sessionID,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.opts.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

func redirectAuth(w http.ResponseWriter, req *http.Request, path string) {
	if isHTMX(req) {
		w.Header().Set("HX-Redirect", path)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, req, path, http.StatusSeeOther)
}

func isHTMX(req *http.Request) bool {
	return req.Header.Get("HX-Request") == "true"
}

func writeAuthMessage(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<p class="text-sm text-red-200">%s</p>`, html.EscapeString(message))
}

func writeAuthHTML(w http.ResponseWriter, rawHTML string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<p class="text-sm text-red-200">%s</p>`, rawHTML)
}

func writeAuthSuccess(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<p class="text-sm text-green-200">%s</p>`, html.EscapeString(message))
}

func setResendCooldown(w http.ResponseWriter, seconds int) {
	if seconds <= 0 {
		return
	}
	w.Header().Set("HX-Trigger", fmt.Sprintf(`{"resend-cooldown":{"seconds":%d}}`, seconds))
}

// cooldownRemaining derives how long the resend button must stay disabled from
// the stored code expiry, so the limit survives page reloads and restarts.
func cooldownRemaining(expiresAt string, ttl, cooldown time.Duration) int {
	if expiresAt == "" {
		return 0
	}
	expires, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return 0
	}
	issued := expires.Add(-ttl)
	cooldownEnd := issued.Add(cooldown)
	now := time.Now().UTC()
	if !now.Before(cooldownEnd) {
		return 0
	}
	seconds := int(cooldownEnd.Sub(now).Seconds())
	if seconds < 1 {
		seconds = 1
	}
	return seconds
}

func (r *Router) verificationResendCooldown(email string) int {
	email, ok := normalizeEmail(email)
	if !ok {
		return 0
	}
	user, err := r.store.GetUserByEmail(email)
	if err != nil || user.EmailVerified {
		return 0
	}
	return cooldownRemaining(user.VerificationExpiresAt, verificationCodeTTL, codeResendCooldown)
}

func (r *Router) resetResendCooldown(email string) int {
	email, ok := normalizeEmail(email)
	if !ok {
		return 0
	}
	user, err := r.store.GetUserByEmail(email)
	if err != nil || !user.EmailVerified {
		return 0
	}
	return cooldownRemaining(user.ResetExpiresAt, passwordResetTTL, codeResendCooldown)
}

func (r *Router) renderRegisterPage(w http.ResponseWriter, req *http.Request, message string) {
	schools, err := r.store.ListSchools()
	if err != nil {
		telemetry.Error(req.Context(), "register.schools_failed", err)
		http.Error(w, "No se pudieron cargar los colegios", http.StatusInternalServerError)
		return
	}
	render.RenderWithLayout(w, req, body.Register(schools, message))
}

func (r *Router) renderRegisterError(w http.ResponseWriter, req *http.Request, message string) {
	if isHTMX(req) {
		writeAuthMessage(w, message)
		return
	}
	r.renderRegisterPage(w, req, message)
}

func (r *Router) renderVerifyError(w http.ResponseWriter, req *http.Request, email, message string) {
	if isHTMX(req) {
		writeAuthMessage(w, message)
		return
	}
	render.RenderWithLayout(w, req, body.Verify(email, message, r.verificationResendCooldown(email)))
}

func (r *Router) renderResetError(w http.ResponseWriter, req *http.Request, email, message string) {
	if isHTMX(req) {
		writeAuthMessage(w, message)
		return
	}
	render.RenderWithLayout(w, req, body.ResetPassword(email, message, r.resetResendCooldown(email)))
}
