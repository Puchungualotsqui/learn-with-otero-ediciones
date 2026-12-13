package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
	"frontend/templates/components/admin/adminMessage"
	"frontend/templates/components/admin/adminUserModify"
	"frontend/templates/components/admin/adminUserModifyForm"
	"frontend/templates/components/admin/adminUserSearch"
	"frontend/templates/components/admin/adminUserSearchResults"
	"net/http"
	"strconv"
	"strings"
)

func HandleAdminUserModifyDefault(w http.ResponseWriter, r *http.Request) {
	username := r.URL.Query().Get("username")
	render.RenderWithLayout(w, r, adminUserModify.AdminUserModify(username), body.Home)
}

func HandleAdminUserModifySearch(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	identifier := r.URL.Query().Get("username")

	user, err := store.GetUserByIdentifier(identifier)
	if err != nil {
		http.Error(w, "Usuario no encontrado", http.StatusNotFound)
		return
	}

	classes, err := store.GetClassesByUsername(user.Username)
	if err != nil {
		telemetry.Error(r.Context(), "admin.user.classes_failed", err, "username", user.Username)
		http.Error(w, "Error getting classes", http.StatusNotFound)
		return
	}

	schools, err := store.ListSchools()
	if err != nil {
		telemetry.Error(r.Context(), "admin.user.schools_failed", err, "username", user.Username)
		http.Error(w, "Error getting schools", http.StatusInternalServerError)
		return
	}

	adminUserModifyForm.AdminUserModifyForm(user, classes, schools, sqlite.Grades).Render(r.Context(), w)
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

	username := strings.TrimSpace(r.FormValue("username"))
	firstName := strings.TrimSpace(r.FormValue("first_name"))
	secondName := strings.TrimSpace(r.FormValue("second_name"))
	firstLastName := strings.TrimSpace(r.FormValue("first_last_name"))
	secondLastName := strings.TrimSpace(r.FormValue("second_last_name"))
	role := strings.TrimSpace(r.FormValue("role"))
	phone := strings.TrimSpace(r.FormValue("phone"))
	email := strings.TrimSpace(r.FormValue("email"))
	schoolIDs := parseIDList(r.Form["school_ids"])
	grades := r.Form["grades"]

	if username == "" || firstName == "" || firstLastName == "" || role == "" || phone == "" || email == "" {
		http.Error(w, "Missing field", http.StatusBadRequest)
		return
	}

	if err := store.UpdateUser(username, sqlite.UserUpdate{
		FirstName:      firstName,
		SecondName:     secondName,
		FirstLastName:  firstLastName,
		SecondLastName: secondLastName,
		Role:           role,
		PhoneNumber:    phone,
		Email:          email,
		SchoolIDs:      schoolIDs,
		Grades:         grades,
	}); err != nil {
		telemetry.Error(r.Context(), "admin.user.update_failed", err, "username", username)
		message := "No se pudo actualizar el usuario."
		switch {
		case errors.Is(err, sqlite.ErrEmailInUse):
			message = "Ese correo ya está registrado por otro usuario."
		case errors.Is(err, sqlite.ErrProfileInvalid):
			message = "Perfil inválido: un estudiante necesita exactamente un colegio y un grado; un profesor, al menos uno de cada uno."
		}
		adminMessage.AdminMessage("⚠️ No se pudo actualizar", message, "", "").Render(r.Context(), w)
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

	adminMessage.AdminMessage(
		"✅ Usuario actualizado",
		fmt.Sprintf("El usuario %s fue actualizado.", username),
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

func parseIDList(values []string) []int {
	result := make([]int, 0, len(values))
	for _, value := range values {
		if id, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && id > 0 {
			result = append(result, id)
		}
	}
	return result
}
