package admin

import (
	"errors"
	"fmt"
	"frontend/database/sqlite"
	"frontend/internal/render"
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
	fmt.Println("📥 [HandleAdminAssetManagerDefault] Request received")

	subjects, err := store.ListSubjects()
	if err != nil {
		http.Error(w, "Error fetching subjects", http.StatusInternalServerError)
		return
	}

	names := make([]string, len(subjects))
	for i, s := range subjects {
		names[i] = s.Name
	}

	render.RenderWithLayout(w, r, panelsContent.PanelsContent(adminAssetManager.AdminAssetManager(names), pdfViewerFrame.PdfViewerFrame("")), body.Home)
	fmt.Println("  ✔ Render complete")
}

func HandleAdminAssetList(store *sqlite.Store, w http.ResponseWriter, r *http.Request) {
	fmt.Println("📥 [HandleAdminAssetList]")

	subject := r.URL.Query().Get("subject")
	grade := r.URL.Query().Get("grade")

	if subject == "" || grade == "" {
		http.Error(w, "Missing subject or grade", http.StatusBadRequest)
		return
	}

	assets, err := store.ListAssets(subject, grade)
	if err != nil {
		fmt.Printf("❌ Error listing assets: %v\n", err)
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

	for i, fHeader := range files {
		fmt.Printf("🚀 [FILE-%d] Processing: %s\n", i, fHeader.Filename)

		file, err := fHeader.Open()
		if err != nil {
			fmt.Printf("❌ [FILE-%d] Error opening: %v\n", i, err)
			continue
		}

		_, err = store.CreateAsset(storage, subject, grade, fHeader.Filename, studentVis, professorVis, file)
		_ = file.Close()

		if err != nil {
			fmt.Printf("❌ [FILE-%d] CreateAsset Failed: %v\n", i, err)
			continue
		}
	}

	assets, err := store.ListAssets(subject, grade)
	if err != nil {
		fmt.Printf("❌ [ERROR] Failed to list assets: %v\n", err)
		http.Error(w, "Error al listar recursos", http.StatusInternalServerError)
		return
	}

	fmt.Println("🎨 [FINISH] Rendering AdminAssetList component")
	adminAssetList.AdminAssetList(assets, subject, grade).Render(r.Context(), w)
}

func HandleAdminAssetManageDelete(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request) {
	subject := r.FormValue("subject")
	grade := r.FormValue("grade")
	name := r.FormValue("name")

	if subject == "" || grade == "" || name == "" {
		http.Error(w, "Missing parameters", http.StatusBadRequest)
		return
	}

	asset, err := store.GetAsset(subject, grade, name)
	if err != nil {
		fmt.Printf("❌ Error getting asset to delete: %v\n", err)
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}

	if err := storage.DeleteFile(r.Context(), asset.OriginalName); err != nil {
		fmt.Printf("⚠️ Failed deleting file from storage: %v\n", err)
	}

	if err := store.DeleteAsset(subject, grade, name); err != nil {
		fmt.Printf("❌ Error deleting asset from DB: %v\n", err)
		http.Error(w, "Failed to delete asset", http.StatusInternalServerError)
		return
	}

	assets, err := store.ListAssets(subject, grade)
	if err != nil {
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

	err := store.UpdateAssetVisibility(subject, grade, name, target, isVisible)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func HandleAdminAssetView(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request) {
	fmt.Println("📥 [HandleAdminAssetView] Request received")

	subject := r.URL.Query().Get("subject")
	grade := r.URL.Query().Get("grade")
	name := r.URL.Query().Get("name")

	if subject == "" || grade == "" || name == "" {
		fmt.Printf(
			"❌ Missing parameter(s): subject=%q | grade=%q | name=%q\n",
			subject, grade, name,
		)
		http.Error(w, "Missing subject, grade, or name", http.StatusBadRequest)
		return
	}

	asset, err := store.GetAsset(subject, grade, name)
	if err != nil || asset == nil {
		fmt.Printf("❌ Error getting asset: %v\n", err)
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}

	fmt.Println("original name:", asset.OriginalName)

	temporaryLink, err := storage.GetTemporaryLink(r.Context(), asset.OriginalName, 3*time.Minute)
	if err != nil {
		fmt.Printf("❌ Error generating temporary link: %v\n", err)
		http.Error(w, "Error generating temporary link", http.StatusInternalServerError)
		return
	}

	fmt.Printf("✅ Temporary link generated: %s\n", temporaryLink)
	pdfViewerFrame.PdfViewerFrame(temporaryLink).Render(r.Context(), w)
}

func HandleAdminAssetRefresh(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request) {
	if err := verifyAdminPassword(r); err != nil {
		if errors.Is(err, errAdminPasswordNotConfigured) {
			http.Error(w, "ADMIN_PASSWORD no configurado", http.StatusInternalServerError)
			return
		}
		http.Error(w, "Contraseña de administrador incorrecta", http.StatusForbidden)
		return
	}

	if !refreshMu.TryLock() {
		http.Error(w, "A refresh is already running", http.StatusConflict)
		return
	}

	go func() {
		defer refreshMu.Unlock()
		store.RefreshAssets(storage)
	}()

	w.WriteHeader(http.StatusNoContent)
}
