package admin

import (
	"errors"
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/storage"
	"frontend/templates/body"
	"frontend/templates/components/admin/adminAssetList"
	"frontend/templates/components/admin/adminAssetManager"
	"frontend/templates/components/panelsContent"
	"frontend/templates/components/pdfViewer/pdfViewerFrame"
	"net/http"
	"sync"
	"time"
)

var refreshMu sync.Mutex

func HandleAdminAssetManagerDefault(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	subjects, err := store.ListSubjects()
	if err != nil {
		telemetry.Error(r.Context(), "admin.assets.subjects_failed", err)
		http.Error(w, "Error fetching subjects", http.StatusInternalServerError)
		return
	}

	names := make([]string, len(subjects))
	for i, s := range subjects {
		names[i] = s.Name
	}

	render.RenderWithLayout(w, r, panelsContent.PanelsContent(adminAssetManager.AdminAssetManager(names), pdfViewerFrame.PdfViewerFrame("")), body.Home)
}

func HandleAdminAssetList(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	subject := r.URL.Query().Get("subject")
	grade := r.URL.Query().Get("grade")

	if subject == "" || grade == "" {
		http.Error(w, "Missing subject or grade", http.StatusBadRequest)
		return
	}

	assets, err := store.ListAssets(subject, grade)
	if err != nil {
		telemetry.Error(r.Context(), "admin.assets.list_failed", err, "subject", subject, "grade", grade)
		http.Error(w, "Error listing assets", http.StatusInternalServerError)
		return
	}

	adminAssetList.AdminAssetList(assets, subject, grade).Render(r.Context(), w)
}

func HandleAdminAssetManageUpload(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 200<<20)
	if err := r.ParseMultipartForm(150 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "El archivo es demasiado grande", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Error al procesar el formulario", http.StatusBadRequest)
		return
	}

	subject := r.FormValue("subject")
	grade := r.FormValue("grade")
	studentVis := r.FormValue("studentVisibility") == "on" || r.FormValue("studentVisibility") == "true"
	professorVis := r.FormValue("professorVisibility") == "on" || r.FormValue("professorVisibility") == "true"
	files := r.MultipartForm.File["uploads"]

	if subject == "" || grade == "" {
		http.Error(w, "Faltan datos (materia o grado)", http.StatusBadRequest)
		return
	}

	uploaded := 0
	failed := 0
	for _, fileHeader := range files {
		file, err := fileHeader.Open()
		if err != nil {
			failed++
			telemetry.Error(r.Context(), "admin.asset.open_failed", err,
				"subject", subject, "grade", grade, "file_name", fileHeader.Filename)
			continue
		}

		_, err = store.CreateAsset(storage, subject, grade, fileHeader.Filename, studentVis, professorVis, file)
		_ = file.Close()
		if err != nil {
			failed++
			telemetry.Error(r.Context(), "admin.asset.upload_failed", err,
				"subject", subject, "grade", grade, "file_name", fileHeader.Filename)
			continue
		}
		uploaded++
	}

	telemetry.Event(r.Context(), "admin.assets.uploaded",
		"subject", subject,
		"grade", grade,
		"uploaded", uploaded,
		"failed", failed,
		"student_visibility", studentVis,
		"professor_visibility", professorVis,
	)

	assets, err := store.ListAssets(subject, grade)
	if err != nil {
		telemetry.Error(r.Context(), "admin.assets.list_failed", err, "subject", subject, "grade", grade)
		http.Error(w, "Error al listar recursos", http.StatusInternalServerError)
		return
	}

	adminAssetList.AdminAssetList(assets, subject, grade).Render(r.Context(), w)
}

func HandleAdminAssetManageDelete(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	subject := r.FormValue("subject")
	grade := r.FormValue("grade")
	name := r.FormValue("name")

	if subject == "" || grade == "" || name == "" {
		http.Error(w, "Missing parameters", http.StatusBadRequest)
		return
	}

	if err := store.ArchiveAsset(subject, grade, name); err != nil {
		telemetry.Error(r.Context(), "admin.asset.archive_failed", err,
			"subject", subject, "grade", grade, "name", name)
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}

	telemetry.Event(r.Context(), "admin.asset.archived", "subject", subject, "grade", grade, "name", name)

	assets, err := store.ListAssets(subject, grade)
	if err != nil {
		telemetry.Error(r.Context(), "admin.assets.list_failed", err, "subject", subject, "grade", grade)
		http.Error(w, "Error listing assets", http.StatusInternalServerError)
		return
	}
	adminAssetList.AdminAssetList(assets, subject, grade).Render(r.Context(), w)
}

func HandleAdminAssetManageVisibility(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	subject := r.URL.Query().Get("subject")
	grade := r.URL.Query().Get("grade")
	target := r.URL.Query().Get("target")

	if name == "" || subject == "" || grade == "" || (target != "student" && target != "professor") {
		http.Error(w, "Missing parameters", http.StatusBadRequest)
		return
	}

	isVisible := r.URL.Query().Get("value") == "true"

	if err := store.UpdateAssetVisibility(subject, grade, name, target, isVisible); err != nil {
		telemetry.Error(r.Context(), "admin.asset.visibility_failed", err,
			"subject", subject, "grade", grade, "name", name, "target", target)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.asset.visibility_changed",
		"subject", subject, "grade", grade, "name", name,
		"target", target, "visible", isVisible,
	)
	w.WriteHeader(http.StatusNoContent)
}

func HandleAdminAssetView(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request) {
	subject := r.URL.Query().Get("subject")
	grade := r.URL.Query().Get("grade")
	name := r.URL.Query().Get("name")

	if subject == "" || grade == "" || name == "" {
		http.Error(w, "Missing subject, grade, or name", http.StatusBadRequest)
		return
	}

	asset, err := store.GetAsset(subject, grade, name)
	if err != nil || asset == nil {
		telemetry.Error(r.Context(), "admin.asset.lookup_failed", err,
			"subject", subject, "grade", grade, "name", name)
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}

	temporaryLink, err := storage.GetTemporaryLink(r.Context(), asset.OriginalName, 3*time.Minute)
	if err != nil {
		telemetry.Error(r.Context(), "admin.asset.link_failed", err,
			"subject", subject, "grade", grade, "name", name)
		http.Error(w, "Error generating temporary link", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "admin.asset.viewed", "subject", subject, "grade", grade, "name", name)
	pdfViewerFrame.PdfViewerFrame(temporaryLink).Render(r.Context(), w)
}

func HandleAdminAssetRefresh(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request) {
	if err := verifyAdminPassword(r); err != nil {
		telemetry.Event(r.Context(), "admin.assets.refresh_denied", "reason", err.Error())
		if errors.Is(err, errAdminPasswordNotConfigured) {
			http.Error(w, "ADMIN_PASSWORD no configurado", http.StatusInternalServerError)
			return
		}
		http.Error(w, "Contraseña de administrador incorrecta", http.StatusForbidden)
		return
	}

	if !refreshMu.TryLock() {
		telemetry.Event(r.Context(), "admin.assets.refresh_busy")
		http.Error(w, "A refresh is already running", http.StatusConflict)
		return
	}

	telemetry.Event(r.Context(), "admin.assets.refresh_started")
	go func() {
		defer refreshMu.Unlock()
		stats, err := store.RefreshAssets(storage)
		if err != nil {
			telemetry.Error(r.Context(), "admin.assets.refresh_failed", err)
			return
		}
		telemetry.Event(r.Context(), "admin.assets.refresh_completed",
			"listed", stats.Listed,
			"created", stats.Created,
			"updated", stats.Updated,
			"hidden", stats.Hidden,
		)
	}()

	w.WriteHeader(http.StatusNoContent)
}
