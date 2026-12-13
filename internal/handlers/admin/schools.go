package admin

import (
	"encoding/json"
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
	"frontend/templates/components/admin/adminSchoolManager"
	"net/http"
	"strings"
)

func HandleAdminSchoolsManagerDefault(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	schools, err := store.ListSchools()
	if err != nil {
		telemetry.Error(r.Context(), "admin.schools.list_failed", err)
		http.Error(w, "Error fetching schools", http.StatusInternalServerError)
		return
	}

	render.RenderWithLayout(w, r, adminSchoolManager.AdminSchoolManager(schools, "", false), body.Home)
}

func HandleAdminSchoolManagerUpdate(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	raw := r.FormValue("school_data")
	if raw == "" {
		http.Error(w, "No school data", http.StatusBadRequest)
		return
	}

	var payload struct {
		Add    []string `json:"add"`
		Rename []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"rename"`
		Del []int `json:"del"`
	}

	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return
	}

	addNames := make([]string, 0, len(payload.Add))
	for _, name := range payload.Add {
		name = strings.TrimSpace(name)
		if name != "" {
			addNames = append(addNames, name)
		}
	}

	renames := make([]sqlite.SchoolRename, 0, len(payload.Rename))
	for _, rename := range payload.Rename {
		name := strings.TrimSpace(rename.Name)
		if rename.ID > 0 && name != "" {
			renames = append(renames, sqlite.SchoolRename{ID: rename.ID, Name: name})
		}
	}

	updateErr := store.UpdateSchools(addNames, renames, payload.Del)
	if updateErr != nil {
		telemetry.Error(r.Context(), "admin.schools.update_failed", updateErr,
			"added", len(addNames), "renamed", len(renames), "deleted", len(payload.Del))
	}

	schools, err := store.ListSchools()
	if err != nil {
		telemetry.Error(r.Context(), "admin.schools.list_failed", err)
		http.Error(w, "Error fetching schools", http.StatusInternalServerError)
		return
	}

	if updateErr != nil {
		adminSchoolManager.AdminSchoolManager(schools, "No se pudieron actualizar los colegios: "+updateErr.Error(), true).Render(r.Context(), w)
		return
	}

	telemetry.Event(r.Context(), "admin.schools.updated",
		"added", len(addNames), "renamed", len(renames), "deleted", len(payload.Del))

	adminSchoolManager.AdminSchoolManager(schools, "Colegios actualizados correctamente.", false).Render(r.Context(), w)
}
