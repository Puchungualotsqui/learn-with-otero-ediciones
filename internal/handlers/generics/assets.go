package generics

import (
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/storage"
	"frontend/templates/body"
	"frontend/templates/components/panelsContent"
	"frontend/templates/components/pdfViewer/pdfViewer"
	"frontend/templates/components/pdfViewer/pdfViewerFrame"
	"net/http"
	"strconv"
	"time"
)

func HandleAssetsDefault(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classId int, professor bool) {
	classIdString := strconv.Itoa(classId)

	class, err := store.GetClass(classId)
	if err != nil {
		telemetry.Error(r.Context(), "assets.class_load_failed", err, "class_id", classId)
		http.Error(w, "Error getting class", http.StatusInternalServerError)
		return
	}

	assets, err := store.ListAssets(class.Subject, class.Grade)
	if err != nil {
		telemetry.Error(r.Context(), "assets.list_failed", err,
			"class_id", classId, "subject", class.Subject, "grade", class.Grade)
		http.Error(w, "Error getting assets", http.StatusInternalServerError)
		return
	}

	assets = sqlite.FilterInvalidAssets(assets, professor)

	render.RenderWithLayout(
		w,
		r,
		panelsContent.PanelsContent(pdfViewer.PdfViewer("", assets, classIdString)),
		body.Home,
	)
}

func HandleGetAsset(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request, classId int, assetName string, professor bool) {
	class, err := store.GetClass(classId)
	if err != nil {
		http.Error(w, "Class not found", http.StatusNotFound)
		return
	}

	asset, err := store.GetAsset(class.Subject, class.Grade, assetName)
	if err != nil {
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}

	if professor && !asset.ProfessorVisibility {
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}
	if !professor && !asset.StudentVisibility {
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}

	temporaryLink, err := storage.GetTemporaryLink(r.Context(), asset.OriginalName, 3*time.Minute)
	if err != nil {
		telemetry.Error(r.Context(), "asset.link_failed", err,
			"class_id", classId, "asset", assetName)
		http.Error(w, "Error generating temporary link", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "asset.viewed",
		"class_id", classId,
		"subject", class.Subject,
		"grade", class.Grade,
		"asset", assetName,
	)
	pdfViewerFrame.PdfViewerFrame(temporaryLink).Render(r.Context(), w)
}
