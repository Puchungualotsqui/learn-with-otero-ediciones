package admin

import (
	"errors"
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
	"frontend/templates/components/admin/adminActivationBatchDetail"
	"frontend/templates/components/admin/adminActivationBatches"
	"net/http"
	"strconv"
	"strings"
)

func adminActivationSubjectNames(store *sqlite.Store) ([]string, error) {
	subjects, err := store.ListSubjects()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(subjects))
	for i, subject := range subjects {
		names[i] = subject.Name
	}
	return names, nil
}

func containsAdminSubject(names []string, target string) bool {
	for _, name := range names {
		if name == target {
			return true
		}
	}
	return false
}

func HandleAdminSubjectCodesDefault(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	batches, err := store.ListActivationBatches()
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_batches.list_failed", err)
		http.Error(w, "No se pudieron cargar los lotes de códigos", http.StatusInternalServerError)
		return
	}
	render.RenderWithLayout(w, r, adminActivationBatches.ActivationBatches(batches), body.Home)
}

func HandleAdminSubjectCodesNewModal(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	names, err := adminActivationSubjectNames(store)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_batches.subjects_failed", err)
		http.Error(w, "No se pudieron cargar las materias", http.StatusInternalServerError)
		return
	}
	adminActivationBatches.ActivationBatchCreateModal(names, "", "", "", "").Render(r.Context(), w)
}

func HandleAdminSubjectCodesCreate(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	subject := strings.TrimSpace(r.FormValue("subject"))
	countRaw := strings.TrimSpace(r.FormValue("count"))

	names, err := adminActivationSubjectNames(store)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_batches.subjects_failed", err)
		http.Error(w, "No se pudieron cargar las materias", http.StatusInternalServerError)
		return
	}

	fail := func(message string) {
		adminActivationBatches.ActivationBatchCreateModal(names, message, name, countRaw, subject).Render(r.Context(), w)
	}

	if name == "" {
		fail("Ingresa un nombre para el lote.")
		return
	}
	if len([]rune(name)) > 100 {
		fail("El nombre del lote no puede tener más de 100 caracteres.")
		return
	}
	if subject == "" {
		fail("Selecciona una materia.")
		return
	}
	if !containsAdminSubject(names, subject) {
		fail("La materia seleccionada no es válida.")
		return
	}
	count, err := strconv.Atoi(countRaw)
	if err != nil || count <= 0 {
		fail("Ingresa una cantidad válida de códigos.")
		return
	}
	if count > 1000 {
		fail("La cantidad máxima por lote es 1000 códigos.")
		return
	}

	batch, err := store.CreateActivationBatch(name, subject, count)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_batch.create_failed", err,
			"subject", subject, "count", count)
		fail("No se pudo crear el lote. Intenta de nuevo.")
		return
	}

	telemetry.Event(r.Context(), "admin.activation_batch.created",
		"batch_id", batch.ID,
		"subject", subject,
		"count", count,
	)

	w.Header().Set("HX-Redirect", "/admin/subject/codes")
	w.WriteHeader(http.StatusOK)
}

func HandleAdminSubjectCodesBatch(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	batchID, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("batch_id")))
	if err != nil || batchID <= 0 {
		http.Error(w, "Lote inválido", http.StatusBadRequest)
		return
	}

	batch, err := store.GetActivationBatch(batchID)
	if err != nil {
		if errors.Is(err, sqlite.ErrActivationBatchNotFound) {
			http.Error(w, "Lote no encontrado", http.StatusNotFound)
			return
		}
		telemetry.Error(r.Context(), "admin.activation_batch.lookup_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudo cargar el lote", http.StatusInternalServerError)
		return
	}

	codes, err := store.ListActivationCodesByBatch(batchID)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_codes.list_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudieron cargar los códigos", http.StatusInternalServerError)
		return
	}

	render.RenderWithLayout(w, r,
		adminActivationBatchDetail.ActivationBatchDetail(batch, codes),
		body.Home,
	)
}

func renderActivationBatchesPanel(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	batches, err := store.ListActivationBatches()
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_batches.list_failed", err)
		http.Error(w, "No se pudieron cargar los lotes de códigos", http.StatusInternalServerError)
		return
	}
	adminActivationBatches.ActivationBatchesPanel(batches).Render(r.Context(), w)
}

func renderActivationBatchPanel(store *sqlite.Store, w http.ResponseWriter, r *http.Request, batchID int) {
	batch, err := store.GetActivationBatch(batchID)
	if err != nil {
		if errors.Is(err, sqlite.ErrActivationBatchNotFound) {
			http.Error(w, "Lote no encontrado", http.StatusNotFound)
			return
		}
		telemetry.Error(r.Context(), "admin.activation_batch.lookup_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudo cargar el lote", http.StatusInternalServerError)
		return
	}

	codes, err := store.ListActivationCodesByBatch(batchID)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_codes.list_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudieron cargar los códigos", http.StatusInternalServerError)
		return
	}

	adminActivationBatchDetail.ActivationBatchCodesPanel(batch, codes).Render(r.Context(), w)
}

func HandleAdminSubjectCodesBatchInvalidate(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	batchID, err := strconv.Atoi(strings.TrimSpace(r.FormValue("batch_id")))
	if err != nil || batchID <= 0 {
		http.Error(w, "Lote inválido", http.StatusBadRequest)
		return
	}

	if err := store.InvalidateBatchCodes(batchID); err != nil {
		if errors.Is(err, sqlite.ErrActivationBatchNotFound) {
			http.Error(w, "Lote no encontrado", http.StatusNotFound)
			return
		}
		telemetry.Error(r.Context(), "admin.activation_batch.invalidate_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudieron invalidar los códigos", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.activation_batch.invalidated", "batch_id", batchID)

	if r.FormValue("view") == "list" {
		renderActivationBatchesPanel(store, w, r)
		return
	}
	renderActivationBatchPanel(store, w, r, batchID)
}

func HandleAdminSubjectCodesBatchReactivate(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	batchID, err := strconv.Atoi(strings.TrimSpace(r.FormValue("batch_id")))
	if err != nil || batchID <= 0 {
		http.Error(w, "Lote inválido", http.StatusBadRequest)
		return
	}

	if err := store.ReactivateBatchCodes(batchID); err != nil {
		if errors.Is(err, sqlite.ErrActivationBatchNotFound) {
			http.Error(w, "Lote no encontrado", http.StatusNotFound)
			return
		}
		telemetry.Error(r.Context(), "admin.activation_batch.reactivate_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudieron reactivar los códigos", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.activation_batch.reactivated", "batch_id", batchID)

	if r.FormValue("view") == "list" {
		renderActivationBatchesPanel(store, w, r)
		return
	}
	renderActivationBatchPanel(store, w, r, batchID)
}

func HandleAdminSubjectCodesToggle(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	codeID, err := strconv.Atoi(strings.TrimSpace(r.FormValue("code_id")))
	if err != nil || codeID <= 0 {
		http.Error(w, "Código inválido", http.StatusBadRequest)
		return
	}

	batchID, err := store.ToggleActivationCode(codeID)
	if err != nil {
		if errors.Is(err, sqlite.ErrActivationCodeNotFound) {
			http.Error(w, "Código no encontrado", http.StatusNotFound)
			return
		}
		if errors.Is(err, sqlite.ErrActivationCodeUsed) {
			http.Error(w, "El código ya fue utilizado y no puede cambiar de estado.", http.StatusBadRequest)
			return
		}
		telemetry.Error(r.Context(), "admin.activation_code.toggle_failed", err, "code_id", codeID)
		http.Error(w, "No se pudo actualizar el código", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.activation_code.toggled", "code_id", codeID)
	renderActivationBatchPanel(store, w, r, batchID)
}
