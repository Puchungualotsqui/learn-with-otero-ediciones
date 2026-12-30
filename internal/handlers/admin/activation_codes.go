package admin

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"frontend/database/models"
	"frontend/database/sqlite"
	"frontend/helper"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
	"frontend/templates/components/admin/adminActivationBatchDetail"
	"frontend/templates/components/admin/adminActivationBatches"
	"net/http"
	"slices"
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
	adminActivationBatches.ActivationBatchCreateModal(names, sqlite.Grades, "", "", "", "", "").Render(r.Context(), w)
}

func HandleAdminSubjectCodesCreate(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	subject := strings.TrimSpace(r.FormValue("subject"))
	grade := strings.TrimSpace(r.FormValue("grade"))
	countRaw := strings.TrimSpace(r.FormValue("count"))

	names, err := adminActivationSubjectNames(store)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_batches.subjects_failed", err)
		http.Error(w, "No se pudieron cargar las materias", http.StatusInternalServerError)
		return
	}

	fail := func(message string) {
		adminActivationBatches.ActivationBatchCreateModal(names, sqlite.Grades, message, name, countRaw, subject, grade).Render(r.Context(), w)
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
	if grade == "" {
		fail("Selecciona un curso.")
		return
	}
	if !slices.Contains(sqlite.Grades, grade) {
		fail("El curso seleccionado no es válido.")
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

	batch, err := store.CreateActivationBatch(name, subject, grade, count)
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

func parseExportFlag(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes", "si", "sí":
		return true
	default:
		return false
	}
}

func exportShouldExclude(r *http.Request, excludeParam, includeParam string) bool {
	query := r.URL.Query()
	if values, ok := query[excludeParam]; ok && len(values) > 0 {
		return parseExportFlag(values[0])
	}
	if values, ok := query[includeParam]; ok && len(values) > 0 {
		return !parseExportFlag(values[0])
	}
	return false
}

func loadActivationCodesForExport(store *sqlite.Store, w http.ResponseWriter, r *http.Request) (*models.ActivationBatch, []*models.ActivationCode, bool) {
	batchID, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("batch_id")))
	if err != nil || batchID <= 0 {
		http.Error(w, "Lote inválido", http.StatusBadRequest)
		return nil, nil, false
	}

	batch, err := store.GetActivationBatch(batchID)
	if err != nil {
		if errors.Is(err, sqlite.ErrActivationBatchNotFound) {
			http.Error(w, "Lote no encontrado", http.StatusNotFound)
			return nil, nil, false
		}
		telemetry.Error(r.Context(), "admin.activation_batch.export_lookup_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudo cargar el lote", http.StatusInternalServerError)
		return nil, nil, false
	}

	codes, err := store.ListActivationCodesByBatch(batchID)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_codes.export_list_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudieron cargar los códigos", http.StatusInternalServerError)
		return nil, nil, false
	}

	excludeInvalid := exportShouldExclude(r, "exclude_invalid", "include_invalid")
	excludeUsed := exportShouldExclude(r, "exclude_used", "include_used")

	filtered := make([]*models.ActivationCode, 0, len(codes))
	for _, code := range codes {
		if excludeInvalid && code.State == models.ActivationStateInvalid {
			continue
		}
		if excludeUsed && code.State == models.ActivationStateUsed {
			continue
		}
		filtered = append(filtered, code)
	}

	return batch, filtered, true
}

func HandleAdminSubjectCodesBatchExportCSV(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	batch, codes, ok := loadActivationCodesForExport(store, w, r)
	if !ok {
		return
	}

	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	if err := writer.Write([]string{"Codigo", "Estado", "Estudiante", "Colegio", "Usado el"}); err != nil {
		telemetry.Error(r.Context(), "admin.activation_codes.export_csv_failed", err, "batch_id", batch.ID)
		http.Error(w, "No se pudo generar el CSV", http.StatusInternalServerError)
		return
	}
	for _, code := range codes {
		if err := writer.Write([]string{
			code.Code,
			models.ActivationStateLabel(code.State),
			code.StudentLabel(),
			code.UsedSchool,
			helper.FormatStoredDateTime(code.UsedAt),
		}); err != nil {
			telemetry.Error(r.Context(), "admin.activation_codes.export_csv_failed", err, "batch_id", batch.ID)
			http.Error(w, "No se pudo generar el CSV", http.StatusInternalServerError)
			return
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		telemetry.Error(r.Context(), "admin.activation_codes.export_csv_failed", err, "batch_id", batch.ID)
		http.Error(w, "No se pudo generar el CSV", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="lote-%d-codigos.csv"`, batch.ID))
	_, _ = w.Write(buf.Bytes())
	telemetry.Event(r.Context(), "admin.activation_codes.exported",
		"batch_id", batch.ID, "format", "csv", "count", len(codes))
}

func HandleAdminSubjectCodesBatchExportPDF(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	batch, codes, ok := loadActivationCodesForExport(store, w, r)
	if !ok {
		return
	}

	codeValues := make([]string, len(codes))
	for i, code := range codes {
		codeValues[i] = code.Code
	}
	pdf, err := helper.RenderActivationCodesPDF(codeValues, batch.Subject, batch.Grade)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_codes.export_pdf_failed", err, "batch_id", batch.ID)
		http.Error(w, "No se pudo generar el PDF", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="lote-%d-codigos.pdf"`, batch.ID))
	_, _ = w.Write(pdf)
	telemetry.Event(r.Context(), "admin.activation_codes.exported",
		"batch_id", batch.ID, "format", "pdf", "count", len(codes))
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

func HandleAdminSubjectCodesBatchRename(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	batchID, err := strconv.Atoi(strings.TrimSpace(r.FormValue("batch_id")))
	if err != nil || batchID <= 0 {
		http.Error(w, "Lote inválido", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))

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

	if err := store.RenameActivationBatch(batchID, name); err != nil {
		message := "No se pudo renombrar el lote."
		if errors.Is(err, sqlite.ErrActivationBatchNameTaken) {
			message = "Ya existe un lote con ese nombre."
		} else if errors.Is(err, sqlite.ErrActivationBatchNotFound) {
			http.Error(w, "Lote no encontrado", http.StatusNotFound)
			return
		}
		telemetry.Error(r.Context(), "admin.activation_batch.rename_failed", err, "batch_id", batchID)
		render.RenderWithLayout(w, r, adminActivationBatchDetail.ActivationBatchDetail(batch, codes), body.Home)
		w.WriteHeader(http.StatusOK)
		_ = message
		return
	}

	updated, err := store.GetActivationBatch(batchID)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_batch.lookup_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudo cargar el lote", http.StatusInternalServerError)
		return
	}
	updatedCodes, err := store.ListActivationCodesByBatch(batchID)
	if err != nil {
		telemetry.Error(r.Context(), "admin.activation_codes.list_failed", err, "batch_id", batchID)
		http.Error(w, "No se pudieron cargar los códigos", http.StatusInternalServerError)
		return
	}
	render.RenderWithLayout(w, r, adminActivationBatchDetail.ActivationBatchDetail(updated, updatedCodes), body.Home)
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
