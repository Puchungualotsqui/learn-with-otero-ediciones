package generics

import (
	"errors"
	"frontend/database/models"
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
)

var errAssetNotVisible = errors.New("asset not visible")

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

// resolveVisibleAsset loads a class and an asset, enforcing that the asset is
// visible to the current role. A non-nil error means the asset must not be shown.
func resolveVisibleAsset(store *sqlite.Store, classId int, assetName string, professor bool) (*models.Class, *models.Asset, error) {
	class, err := store.GetClass(classId)
	if err != nil {
		return nil, nil, err
	}

	asset, err := store.GetAsset(class.Subject, class.Grade, assetName)
	if err != nil {
		return nil, nil, err
	}

	if professor && !asset.ProfessorVisibility {
		return nil, nil, errAssetNotVisible
	}
	if !professor && !asset.StudentVisibility {
		return nil, nil, errAssetNotVisible
	}

	return class, asset, nil
}

// HandleGetAsset returns the page-image viewer for an asset. The browser gets a
// viewer shell and fetches rendered page images; it never receives the PDF.
func HandleGetAsset(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classId int, assetName string, professor bool) {
	class, _, err := resolveVisibleAsset(store, classId, assetName, professor)
	if err != nil {
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}

	telemetry.Event(r.Context(), "asset.viewed",
		"class_id", classId,
		"subject", class.Subject,
		"grade", class.Grade,
		"asset", assetName,
	)

	pdfViewerFrame.PdfViewerFrameImages(classId, assetName).Render(r.Context(), w)
}

// HandleAssetPages reports how many pages an asset has so the viewer can build
// its lazy-loaded image list.
func HandleAssetPages(store *sqlite.Store, b2 *storage.B2Storage, w http.ResponseWriter, r *http.Request, classId int, assetName string, professor bool) {
	_, asset, err := resolveVisibleAsset(store, classId, assetName, professor)
	if err != nil {
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}

	pages, err := getPDFRaster().PageCount(r.Context(), b2, asset.OriginalName)
	if err != nil {
		telemetry.Error(r.Context(), "asset.pages_failed", err,
			"class_id", classId, "asset", assetName)
		http.Error(w, "No se pudo cargar el documento", http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(`{"pages":` + strconv.Itoa(pages) + `}`))
}

// HandleAssetPageImage renders a single PDF page to JPEG and serves it. Pages
// are rendered on demand and cached so a small host only pays for pages viewed.
func HandleAssetPageImage(store *sqlite.Store, b2 *storage.B2Storage, w http.ResponseWriter, r *http.Request, classId int, assetName string, page int, professor bool) {
	_, asset, err := resolveVisibleAsset(store, classId, assetName, professor)
	if err != nil {
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}

	image, err := getPDFRaster().RenderPageJPEG(r.Context(), b2, asset.OriginalName, page)
	if err != nil {
		telemetry.Error(r.Context(), "asset.page_render_failed", err,
			"class_id", classId, "asset", assetName, "page", page)
		http.Error(w, "Página no disponible", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(image)
}
