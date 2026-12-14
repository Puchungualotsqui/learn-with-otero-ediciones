package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
	"frontend/templates/components/admin/adminClassCreate"
	"frontend/templates/components/admin/adminClassModify"
	"frontend/templates/components/admin/adminClassModifyForm"
	"frontend/templates/components/admin/adminClassSearch"
	"frontend/templates/components/admin/adminClassSearchResults"
	"frontend/templates/components/admin/adminMessage"
	"net/http"
	"strconv"
	"strings"
)

func HandleAdminClassCreateDefault(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	subjects, err := store.ListSubjects()
	if err != nil {
		telemetry.Error(r.Context(), "admin.classes.subjects_failed", err)
		http.Error(w, "Materias no encontradas", http.StatusNotFound)
		return
	}

	subjectsArray := make([]string, len(subjects))
	for i, subject := range subjects {
		subjectsArray[i] = subject.Name
	}

	render.RenderWithLayout(w, r, adminClassCreate.AdminCreateClass(subjectsArray), body.Home)
}

func HandleAdminClassCreatePost(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Error parsing form", http.StatusBadRequest)
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	description := strings.TrimSpace(r.FormValue("description"))
	subject := strings.TrimSpace(r.FormValue("subject"))
	grade := strings.TrimSpace(r.FormValue("grade"))

	if name == "" || subject == "" || description == "" || grade == "" {
		http.Error(w, "Todos los campos son obligatorios", http.StatusBadRequest)
		return
	}

	class, err := store.CreateClass(name, description, grade, subject)
	if err != nil {
		telemetry.Error(r.Context(), "admin.class.create_failed", err, "subject", subject, "grade", grade)
		http.Error(w, "Error creating the class", http.StatusBadRequest)
		return
	}

	telemetry.Event(r.Context(), "admin.class.created",
		"class_id", class.Id, "subject", subject, "grade", grade)

	message := fmt.Sprintf("Clase creada con éxito (ID: %d) — %s (%s)", class.Id, name, subject)
	modifyURL := fmt.Sprintf("/admin/class/modify?class_id=%d", class.Id)

	adminMessage.AdminMessage(
		"Clase creada correctamente",
		message,
		modifyURL,
		"Ir a modificar esta clase",
	).Render(r.Context(), w)
}

func HandleAdminClassModifyDefault(w http.ResponseWriter, r *http.Request) {

	classId := r.URL.Query().Get("class_id")

	render.RenderWithLayout(w, r, adminClassModify.AdminClassModify(classId), body.Home)
}

func HandleAdminClassModifySearch(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	classId, err := strconv.Atoi(r.URL.Query().Get("class_id"))
	if err != nil {
		http.Error(w, "Class inválida", http.StatusBadRequest)
		return
	}

	class, err := store.GetClass(classId)
	if err != nil {
		telemetry.Error(r.Context(), "admin.class.lookup_failed", err, "class_id", classId)
		http.Error(w, "Class no encontrado", http.StatusNotFound)
		return
	}

	users, err := store.GetClassUsers(classId)
	if err != nil {
		telemetry.Error(r.Context(), "admin.class.users_failed", err, "class_id", classId)
		http.Error(w, "Error getting users", http.StatusNotFound)
		return
	}

	subjects, err := store.ListSubjects()
	if err != nil {
		telemetry.Error(r.Context(), "admin.classes.subjects_failed", err)
		http.Error(w, "Materias no encontradas", http.StatusNotFound)
		return
	}

	subjectsArray := make([]string, len(subjects))
	for i, subject := range subjects {
		subjectsArray[i] = subject.Name
	}

	adminClassModifyForm.AdminClassModifyForm(class, users, subjectsArray).Render(r.Context(), w)
}

func HandleAdminClassModifyUpdate(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	var payload struct {
		Add  []string `json:"add"`
		Keep []string `json:"keep"`
		Del  []string `json:"del"`
	}

	raw := r.FormValue("user_data")
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			http.Error(w, "Invalid user data", http.StatusBadRequest)
			return
		}
	}

	classId := r.FormValue("class_id")
	description := r.FormValue("description")
	grade := r.FormValue("grade")
	name := r.FormValue("name")
	subject := r.FormValue("subject")

	if classId == "" || description == "" || grade == "" || name == "" || subject == "" {
		http.Error(w, "Missing field", http.StatusBadRequest)
		return
	}

	classIdInt, err := strconv.Atoi(classId)
	if err != nil {
		http.Error(w, "Invalid classId", http.StatusNotFound)
		return
	}

	if err := store.UpdateClass(classIdInt, name, description, grade, subject); err != nil {
		telemetry.Error(r.Context(), "admin.class.update_failed", err, "class_id", classIdInt)
		http.Error(w, "Error updating class", http.StatusInternalServerError)
		return
	}

	for _, username := range payload.Add {
		if err := store.AddUserToClass(classIdInt, username); err != nil {
			telemetry.Error(r.Context(), "admin.class.user_add_failed", err,
				"class_id", classIdInt, "username", username)
			http.Error(w, "Error updating class users", http.StatusInternalServerError)
			return
		}
	}

	for _, username := range payload.Keep {
		if err := store.AddUserToClass(classIdInt, username); err != nil {
			telemetry.Error(r.Context(), "admin.class.user_keep_failed", err,
				"class_id", classIdInt, "username", username)
			http.Error(w, "Error updating class users", http.StatusInternalServerError)
			return
		}
	}

	for _, username := range payload.Del {
		if err := store.RemoveUserFromClass(classIdInt, username); err != nil {
			telemetry.Error(r.Context(), "admin.class.user_remove_failed", err,
				"class_id", classIdInt, "username", username)
			http.Error(w, "Error updating class users", http.StatusInternalServerError)
			return
		}
	}

	telemetry.Event(r.Context(), "admin.class.updated",
		"class_id", classIdInt,
		"added", len(payload.Add),
		"kept", len(payload.Keep),
		"removed", len(payload.Del),
	)

	message := fmt.Sprintf("Class: %s . Was modified", classId)
	adminMessage.AdminMessage("Clase actualizada", message, "", "").Render(r.Context(), w)
}

func HandleAdminClassModifyRefreshCode(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	classID, err := strconv.Atoi(strings.TrimSpace(r.FormValue("class_id")))
	if err != nil || classID <= 0 {
		http.Error(w, "Clase inválida", http.StatusBadRequest)
		return
	}

	code, err := store.RefreshClassCode(classID)
	if err != nil {
		if errors.Is(err, sqlite.ErrClassNotFound) {
			http.Error(w, "Clase no encontrada", http.StatusNotFound)
			return
		}
		telemetry.Error(r.Context(), "admin.class.refresh_code_failed", err, "class_id", classID)
		http.Error(w, "Error refrescando el código de la clase", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.class.code_refreshed", "class_id", classID)
	adminClassModifyForm.ClassCodeBox(classID, code).Render(r.Context(), w)
}

func HandleAdminClassModifyDelete(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {
		http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
		return
	}

	classID := strings.TrimSpace(r.FormValue("class_id"))
	if classID == "" {
		classID = strings.TrimSpace(r.URL.Query().Get("class_id"))
	}
	if classID == "" {
		http.Error(w, "Clase no especificada", http.StatusBadRequest)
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

	classIDInt, err := strconv.Atoi(classID)
	if err != nil {
		http.Error(w, "ID de clase inválido", http.StatusBadRequest)
		return
	}

	if err := store.DeleteClass(classIDInt); err != nil {
		telemetry.Error(r.Context(), "admin.class.delete_failed", err, "class_id", classIDInt)
		http.Error(w, "Error eliminando clase", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.class.deleted", "class_id", classIDInt)

	w.Header().Set("HX-Redirect", "/admin/class/search")
	w.WriteHeader(http.StatusOK)
}

func HandleAdminClassSearchDefault(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	subjects, err := store.ListSubjects()
	if err != nil {
		telemetry.Error(r.Context(), "admin.classes.subjects_failed", err)
		http.Error(w, "Materias no encontradas", http.StatusNotFound)
		return
	}

	subjectsArray := make([]string, len(subjects))
	for i, subject := range subjects {
		subjectsArray[i] = subject.Name
	}

	render.RenderWithLayout(w, r, adminClassSearch.AdminClassSearch(subjectsArray), body.Home)
}

func HandleAdminClassSearchLookUp(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {

	idQuery := strings.TrimSpace(r.URL.Query().Get("id"))
	nameQuery := strings.TrimSpace(r.URL.Query().Get("name"))
	descQuery := strings.TrimSpace(r.URL.Query().Get("description"))
	grade := strings.TrimSpace(r.URL.Query().Get("grade"))
	subject := strings.TrimSpace(r.URL.Query().Get("subject"))

	results, err := store.SearchClasses(idQuery, nameQuery, descQuery, grade, subject)
	if err != nil {
		telemetry.Error(r.Context(), "admin.classes.search_failed", err)
		http.Error(w, "Error fetching classes", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.classes.searched", "results", len(results))
	adminClassSearchResults.AdminClassSearchResults(results).Render(r.Context(), w)
}
