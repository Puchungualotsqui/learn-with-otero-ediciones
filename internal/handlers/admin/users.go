package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"frontend/auth"
	"frontend/database/sqlite"
	"frontend/internal/mail"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
	"frontend/templates/components/admin/adminMessage"
	"frontend/templates/components/admin/adminUserCreate"
	"frontend/templates/components/admin/adminUserModify"
	"frontend/templates/components/admin/adminUserModifyForm"
	"frontend/templates/components/admin/adminUserSearch"
	"frontend/templates/components/admin/adminUserSearchResults"
	"html"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode"
)

func HandleAdminUserCreateDefault(w http.ResponseWriter, r *http.Request) {

	render.RenderWithLayout(w, r, adminUserCreate.AdminCreateUser(), body.Home)
}

func HandleAdminUserCreatePost(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Error parsing form data", http.StatusBadRequest)
		return
	}

	firstName := r.FormValue("first_name")
	lastName := r.FormValue("last_name")
	role := r.FormValue("role")
	school := r.FormValue("school")
	grade := r.FormValue("grade")
	email := r.FormValue("email")
	phoneNumber := r.FormValue("phone")

	if firstName == "" || lastName == "" || role == "" || school == "" || grade == "" || email == "" || phoneNumber == "" {
		http.Error(w, "Nombre, apellido, rol, colegio y grado son obligatorios", http.StatusBadRequest)
		return
	}

	user, err := store.CreateUser("", "", firstName, lastName, role, school, grade, email, phoneNumber)
	if err != nil {
		telemetry.Error(r.Context(), "admin.user.create_failed", err, "role", role)
		http.Error(w, "Error creando usuario", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.user.created", "username", user.Username, "role", user.Role)

	fullName := strings.TrimRightFunc(user.FirstName, unicode.IsSpace) + " " + user.LastName

	go func() {
		err := mail.SendWelcomeEmail(user.Email, user.Username, fullName, user.PasswordNotHashed)
		if err != nil {
			telemetry.Error(r.Context(), "admin.user.welcome_email_failed", err, "username", user.Username)
		}
	}()

	message := fmt.Sprintf("Nombre de usuario: %s | Contraseña: %s",
		user.Username, user.PasswordNotHashed)

	modifyURL := fmt.Sprintf("/admin/user/modify?username=%s", url.QueryEscape(user.Username))

	adminMessage.AdminMessage(
		"✅ Usuario creado correctamente",
		message,
		modifyURL,
		"Ir a modificar este usuario",
	).Render(r.Context(), w)

}

func HandleAdminUserModifyDefault(w http.ResponseWriter, r *http.Request) {

	username := r.URL.Query().Get("username")

	render.RenderWithLayout(w, r, adminUserModify.AdminUserModify(username), body.Home)
}

func HandleAdminUserModifySearch(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	username := r.URL.Query().Get("username")

	user, err := store.GetUser(username)
	if err != nil {
		http.Error(w, "Usuario no encontrado", http.StatusNotFound)
		return
	}

	classes, err := store.GetClassesByUsername(username)
	if err != nil {
		telemetry.Error(r.Context(), "admin.user.classes_failed", err, "username", username)
		http.Error(w, "Error getting classes", http.StatusNotFound)
		return
	}

	adminUserModifyForm.AdminUserModifyForm(user, classes).Render(r.Context(), w)
}

func HandleAdminUserModifyUpdate(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	var payload struct {
		Add  []int `json:"add"`
		Keep []int `json:"keep"`
		Del  []int `json:"del"`
	}

	raw := r.FormValue("class_data")
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			http.Error(w, "Invalid class data", http.StatusBadRequest)
			return
		}
	}

	username := r.FormValue("username")
	first := r.FormValue("first_name")
	last := r.FormValue("last_name")
	role := r.FormValue("role")
	school := r.FormValue("school")
	grade := r.FormValue("grade")
	phone := r.FormValue("phone")
	email := r.FormValue("email")

	if username == "" || first == "" || last == "" || role == "" || school == "" || grade == "" || phone == "" || email == "" {
		http.Error(w, "Missing field", http.StatusBadRequest)
		return
	}

	if err := store.UpdateUser(username, first, last, role, school, grade, phone, email); err != nil {
		telemetry.Error(r.Context(), "admin.user.update_failed", err, "username", username)
		http.Error(w, "Error updating user", http.StatusInternalServerError)
		return
	}

	for _, id := range payload.Add {
		if err := store.AddUserToClass(id, username); err != nil {
			telemetry.Error(r.Context(), "admin.user.class_add_failed", err, "username", username, "class_id", id)
			http.Error(w, "Error updating user classes", http.StatusInternalServerError)
			return
		}
	}

	for _, id := range payload.Keep {
		if err := store.AddUserToClass(id, username); err != nil {
			telemetry.Error(r.Context(), "admin.user.class_keep_failed", err, "username", username, "class_id", id)
			http.Error(w, "Error updating user classes", http.StatusInternalServerError)
			return
		}
	}

	for _, id := range payload.Del {
		if err := store.RemoveUserFromClass(id, username); err != nil {
			telemetry.Error(r.Context(), "admin.user.class_remove_failed", err, "username", username, "class_id", id)
			http.Error(w, "Error updating user classes", http.StatusInternalServerError)
			return
		}
	}

	telemetry.Event(r.Context(), "admin.user.updated",
		"username", username,
		"role", role,
		"classes_added", len(payload.Add),
		"classes_kept", len(payload.Keep),
		"classes_removed", len(payload.Del),
	)

	message := fmt.Sprintf("User: %s . Was modified", username)

	adminMessage.AdminMessage(
		"✅ Usuario actualizado",
		message,
		"",
		"",
	).Render(r.Context(), w)
}

func HandleAdminUserRevealPassword(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	username := r.URL.Query().Get("username")
	key := r.Header.Get("HX-Prompt")

	user, err := store.GetUser(username)
	if err != nil {
		http.Error(w, "Usuario no encontrado", http.StatusNotFound)
		return
	}

	plain, err := auth.Decrypt([]byte(key), user.PasswordNotHashed)
	if err != nil {
		http.Error(w, "Error al descifrar contraseña", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.user.password_revealed", "username", username)

	safePassword := html.EscapeString(plain)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<input type="text" id="password-field"
			value="%s"
			readonly
			class="input input-bordered bg-white text-gray-800 text-sm w-40 cursor-not-allowed" />`, safePassword)
}

func HandleAdminUserRememberPassword(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	username := r.URL.Query().Get("username")
	key := os.Getenv("ENC_KEY")

	user, err := store.GetUser(username)
	if err != nil {
		http.Error(w, "Usuario no encontrado", http.StatusNotFound)
		return
	}

	plain, err := auth.Decrypt([]byte(key), user.PasswordNotHashed)
	if err != nil {
		http.Error(w, "Error al descifrar contraseña", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.user.password_reminder_sent", "username", username)

	fullName := strings.TrimRightFunc(user.FirstName, unicode.IsSpace) + " " + user.LastName
	go func() {
		err := mail.SendRememberPasswordEmail(user.Email, user.Username, fullName, plain)
		if err != nil {
			telemetry.Error(r.Context(), "admin.user.password_reminder_failed", err, "username", user.Username)
		}
	}()

	adminMessage.AdminMessage(
		"✅ Recordatorio enviado",
		"Se ha enviado un correo con la contraseña del usuario.",
		"",
		"",
	).Render(r.Context(), w)
}

func HandleAdminUserDelete(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {
		http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
		return
	}

	username := strings.TrimSpace(r.FormValue("username"))
	if username == "" {
		username = strings.TrimSpace(r.URL.Query().Get("username"))
	}
	if username == "" {
		http.Error(w, "Usuario no especificado", http.StatusBadRequest)
		return
	}

	if err := verifyAdminPassword(r); err != nil {
		if errors.Is(err, errAdminPasswordNotConfigured) {
			http.Error(w, "ADMIN_PASSWORD no configurado", http.StatusInternalServerError)
			return
		}
		http.Error(w, "Contraseña de administrador incorrecta", http.StatusForbidden)
		return
	}

	if username == "admin" {
		http.Error(w, "No se puede eliminar el usuario admin", http.StatusForbidden)
		return
	}

	if err := store.DeleteUser(username); err != nil {
		telemetry.Error(r.Context(), "admin.user.delete_failed", err, "username", username)
		http.Error(w, "Error eliminando usuario", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.user.deleted", "username", username)

	w.Header().Set("HX-Redirect", "/admin/user/search")
	w.WriteHeader(http.StatusOK)
}

func HandleAdminUserSearchDefault(w http.ResponseWriter, r *http.Request) {

	render.RenderWithLayout(w, r, adminUserSearch.AdminUserSearch(), body.Home)
}

func HandleAdminUserSearchLookUp(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	grade := strings.TrimSpace(r.URL.Query().Get("grade"))
	school := strings.TrimSpace(r.URL.Query().Get("school"))
	email := strings.TrimSpace(r.URL.Query().Get("email"))
	phone := strings.TrimSpace(r.URL.Query().Get("phone"))
	classIDRaw := strings.TrimSpace(r.URL.Query().Get("class"))

	var classID *int
	if classIDRaw != "" {
		id, err := strconv.Atoi(classIDRaw)
		if err != nil {
			http.Error(w, "Invalid class id", http.StatusBadRequest)
			return
		}
		classID = &id
	}

	users, err := store.SearchUsers(query, role, grade, school, email, phone, classID)
	if err != nil {
		telemetry.Error(r.Context(), "admin.users.search_failed", err)
		http.Error(w, "Error fetching users", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.users.searched", "results", len(users))
	adminUserSearchResults.AdminUserSearchResults(users).Render(r.Context(), w)
}
