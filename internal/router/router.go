package router

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"frontend/database/models"
	"frontend/database/sqlite"
	"frontend/internal/handlers/admin"
	"frontend/internal/handlers/commonUsers"
	"frontend/internal/handlers/generics"
	"frontend/internal/mail"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/storage"
	"frontend/templates/body"
	"frontend/templates/components/home"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Options struct {
	CookieSecure     bool
	TrustProxy       bool
	LoginMaxAttempts int
	LoginWindow      time.Duration
	LoginBlock       time.Duration
	EmailSender      mail.Sender
}

type contextKey string

const (
	authContextKey contextKey = "auth"
	csrfCookieName            = "csrf_token"
	csrfHeaderName            = "X-CSRF-Token"
)

type AuthContext struct {
	User      *models.User
	Professor bool
}

type Router struct {
	store   *sqlite.Store
	storage *storage.B2Storage
	opts    Options
	limiter *loginLimiter
	mailer  mail.Sender
}

func New(store *sqlite.Store, b2 *storage.B2Storage, opts Options) http.Handler {
	if opts.LoginMaxAttempts <= 0 {
		opts.LoginMaxAttempts = 10
	}
	if opts.LoginWindow <= 0 {
		opts.LoginWindow = 5 * time.Minute
	}
	if opts.LoginBlock <= 0 {
		opts.LoginBlock = 15 * time.Minute
	}
	if opts.EmailSender == nil {
		opts.EmailSender = mail.SMTPSender{}
	}

	r := &Router{
		store:   store,
		storage: b2,
		opts:    opts,
		limiter: newLoginLimiter(opts.LoginMaxAttempts, opts.LoginWindow, opts.LoginBlock),
		mailer:  opts.EmailSender,
	}

	public := http.NewServeMux()
	public.HandleFunc("GET /login", r.handleLoginGet)
	public.HandleFunc("POST /login", r.handleLoginPost)
	public.HandleFunc("GET /register", r.handleRegisterGet)
	public.HandleFunc("POST /register", r.handleRegisterPost)
	public.HandleFunc("GET /verify", r.handleVerifyGet)
	public.HandleFunc("POST /verify", r.handleVerifyPost)
	public.HandleFunc("POST /verify/resend", r.handleVerifyResend)
	public.HandleFunc("GET /forgot-password", r.handleForgotPasswordGet)
	public.HandleFunc("POST /forgot-password", r.handleForgotPasswordPost)
	public.HandleFunc("GET /reset-password", r.handleResetPasswordGet)
	public.HandleFunc("POST /reset-password", r.handleResetPasswordPost)
	public.HandleFunc("POST /logout", r.handleLogout)
	public.HandleFunc("GET /healthz", r.handleHealth)

	protected := http.NewServeMux()
	protected.HandleFunc("GET /{$}", r.handleHome)
	protected.HandleFunc("GET /calendar", r.handleCalendar)

	protected.HandleFunc("GET /settings", r.handleSettingsGet)
	protected.HandleFunc("POST /settings/name", r.handleSettingsName)
	protected.HandleFunc("POST /settings/code/name", r.handleSettingsCodeName)
	protected.HandleFunc("POST /settings/code/password", r.handleSettingsCodePassword)
	protected.HandleFunc("POST /settings/code/school", r.handleSettingsCodeSchool)
	protected.HandleFunc("POST /settings/code/grade", r.handleSettingsCodeGrade)
	protected.HandleFunc("POST /settings/password", r.handleSettingsPassword)
	protected.HandleFunc("POST /settings/school", r.handleSettingsSchool)
	protected.HandleFunc("POST /settings/grade", r.handleSettingsGrade)

	protected.HandleFunc("GET /activate/modal", r.handleSubjectActivationModal)
	protected.HandleFunc("POST /activate", r.handleSubjectActivate)

	protected.HandleFunc("GET /classes/create/modal", r.handleClassCreateModal)
	protected.HandleFunc("POST /classes/create", r.handleClassCreatePost)
	protected.HandleFunc("GET /classes/join/modal", r.handleClassJoinModal)
	protected.HandleFunc("POST /classes/join", r.handleClassJoinPost)
	protected.HandleFunc("GET /{class}/estudiantes", r.withClass(r.handleClassStudents))
	protected.HandleFunc("POST /{class}/estudiantes/kick", r.withClass(r.handleClassKickStudent))
	protected.HandleFunc("POST /{class}/estudiantes/refresh-code", r.withClass(r.handleClassRefreshCode))
	protected.HandleFunc("DELETE /{class}/delete", r.withClass(r.handleClassDelete))
	protected.HandleFunc("POST /{class}/delete", r.withClass(r.handleClassDelete))

	protected.HandleFunc("GET /{class}/asignaciones", r.withClass(r.handleAssignmentsDefault))
	protected.HandleFunc("POST /{class}/asignaciones/new", r.withClass(r.handleAssignmentNew))
	protected.HandleFunc("DELETE /{class}/asignaciones/delete", r.withClass(r.handleAssignmentDelete))
	protected.HandleFunc("POST /{class}/asignaciones/{assignment}/update", r.withClass(r.handleAssignmentUpdate))
	protected.HandleFunc("GET /{class}/asignaciones/{assignment}/submissions", r.withClass(r.handleAssignmentSubmissions))
	protected.HandleFunc("GET /{class}/asignaciones/{assignment}/details", r.withClass(r.handleAssignmentDetail))
	protected.HandleFunc("GET /{class}/asignaciones/{assignment}/submission/{username}", r.withClass(r.handleAssignmentSubmission))
	protected.HandleFunc("POST /{class}/asignaciones/{assignment}/submission/update", r.withClass(r.handleSubmissionUpdate))
	protected.HandleFunc("POST /{class}/asignaciones/{assignment}/submission/{username}/grade", r.withClass(r.handleSubmissionGrade))
	protected.HandleFunc("GET /{class}/entregas", r.withClass(r.handleEntregas))
	protected.HandleFunc("GET /{class}/recursos", r.withClass(r.handleAssets))
	protected.HandleFunc("GET /{class}/recursos/get-asset/{asset}", r.withClass(r.handleGetAsset))
	protected.HandleFunc("GET /{class}/recursos/pages/{asset}", r.withClass(r.handleAssetPages))
	protected.HandleFunc("GET /{class}/recursos/page/{asset}/{page}", r.withClass(r.handleAssetPage))

	protected.HandleFunc("GET /admin", r.requireAdmin(r.handleAdminHome))
	protected.HandleFunc("GET /admin/user/modify", r.requireAdmin(r.handleAdminUserModifyDefault))
	protected.HandleFunc("GET /admin/user/modify/search", r.requireAdmin(r.handleAdminUserModifySearch))
	protected.HandleFunc("POST /admin/user/modify/update", r.requireAdmin(r.handleAdminUserModifyUpdate))
	protected.HandleFunc("POST /admin/user/modify/delete", r.requireAdmin(r.handleAdminUserDelete))
	protected.HandleFunc("GET /admin/user/search", r.requireAdmin(r.handleAdminUserSearchDefault))
	protected.HandleFunc("GET /admin/user/search/look-up", r.requireAdmin(r.handleAdminUserSearchLookUp))

	protected.HandleFunc("GET /admin/class/create", r.requireAdmin(r.handleAdminClassCreateDefault))
	protected.HandleFunc("POST /admin/class/create", r.requireAdmin(r.handleAdminClassCreatePost))
	protected.HandleFunc("GET /admin/class/modify", r.requireAdmin(r.handleAdminClassModifyDefault))
	protected.HandleFunc("GET /admin/class/modify/search", r.requireAdmin(r.handleAdminClassModifySearch))
	protected.HandleFunc("POST /admin/class/modify/update", r.requireAdmin(r.handleAdminClassModifyUpdate))
	protected.HandleFunc("POST /admin/class/modify/refresh-code", r.requireAdmin(r.handleAdminClassModifyRefreshCode))
	protected.HandleFunc("POST /admin/class/modify/delete", r.requireAdmin(r.handleAdminClassModifyDelete))
	protected.HandleFunc("GET /admin/class/search", r.requireAdmin(r.handleAdminClassSearchDefault))
	protected.HandleFunc("GET /admin/class/search/look-up", r.requireAdmin(r.handleAdminClassSearchLookUp))

	protected.HandleFunc("GET /admin/subject/manage", r.requireAdmin(r.handleAdminSubjectManagerDefault))
	protected.HandleFunc("POST /admin/subject/manage/update", r.requireAdmin(r.handleAdminSubjectManagerUpdate))
	protected.HandleFunc("GET /admin/subject/rename", r.requireAdmin(r.handleAdminSubjectRenameDefault))
	protected.HandleFunc("POST /admin/subject/rename/update", r.requireAdmin(r.handleAdminSubjectRenameUpdate))
	protected.HandleFunc("GET /admin/subject/codes", r.requireAdmin(r.handleAdminSubjectCodesDefault))
	protected.HandleFunc("GET /admin/subject/codes/new", r.requireAdmin(r.handleAdminSubjectCodesNewModal))
	protected.HandleFunc("POST /admin/subject/codes/create", r.requireAdmin(r.handleAdminSubjectCodesCreate))
	protected.HandleFunc("GET /admin/subject/codes/batch", r.requireAdmin(r.handleAdminSubjectCodesBatch))
	protected.HandleFunc("GET /admin/subject/codes/batch/export/csv", r.requireAdmin(r.handleAdminSubjectCodesBatchExportCSV))
	protected.HandleFunc("GET /admin/subject/codes/batch/export/pdf", r.requireAdmin(r.handleAdminSubjectCodesBatchExportPDF))
	protected.HandleFunc("POST /admin/subject/codes/batch/invalidate", r.requireAdmin(r.handleAdminSubjectCodesBatchInvalidate))
	protected.HandleFunc("POST /admin/subject/codes/batch/reactivate", r.requireAdmin(r.handleAdminSubjectCodesBatchReactivate))
	protected.HandleFunc("POST /admin/subject/codes/batch/rename", r.requireAdmin(r.handleAdminSubjectCodesBatchRename))
	protected.HandleFunc("POST /admin/subject/codes/toggle", r.requireAdmin(r.handleAdminSubjectCodesToggle))

	protected.HandleFunc("GET /admin/school/manage", r.requireAdmin(r.handleAdminSchoolManagerDefault))
	protected.HandleFunc("POST /admin/school/manage/update", r.requireAdmin(r.handleAdminSchoolManagerUpdate))

	protected.HandleFunc("GET /admin/asset/manage", r.requireAdmin(r.handleAdminAssetManagerDefault))
	protected.HandleFunc("GET /admin/asset/manage/list", r.requireAdmin(r.handleAdminAssetList))
	protected.HandleFunc("POST /admin/asset/manage/upload", r.requireAdmin(r.handleAdminAssetUpload))
	protected.HandleFunc("POST /admin/asset/manage/delete", r.requireAdmin(r.handleAdminAssetDelete))
	protected.HandleFunc("POST /admin/asset/manage/visibility", r.requireAdmin(r.handleAdminAssetVisibility))
	protected.HandleFunc("GET /admin/asset/view", r.requireAdmin(r.handleAdminAssetView))
	protected.HandleFunc("POST /admin/asset/refresh", r.requireAdmin(r.handleAdminAssetRefresh))

	public.Handle("/", r.requireAuth(protected))

	return r.requestTelemetry(r.recoverPanic(r.securityHeaders(r.csrf(public))))
}

func authFrom(r *http.Request) *AuthContext {
	auth, ok := r.Context().Value(authContextKey).(*AuthContext)
	if !ok {
		return nil
	}
	return auth
}

func (r *Router) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		redirectToLogin := func() {
			if req.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Redirect(w, req, "/login", http.StatusFound)
		}

		cookie, err := req.Cookie("session_id")
		if err != nil {
			redirectToLogin()
			return
		}

		username, err := r.store.GetUserFromSession(cookie.Value)
		if err != nil {
			redirectToLogin()
			return
		}

		user, err := r.store.GetUser(username)
		if err != nil {
			_ = r.store.DeleteSession(cookie.Value)
			redirectToLogin()
			return
		}

		auth := &AuthContext{
			User:      user,
			Professor: user.Role == "professor",
		}
		telemetry.SetActor(req.Context(), user.Username, user.Role)
		ctx := context.WithValue(req.Context(), authContextKey, auth)
		next.ServeHTTP(w, req.WithContext(ctx))
	})
}

func (r *Router) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		auth := authFrom(req)
		if auth == nil || auth.User.Role != "admin" {
			http.Error(w, "Not allowed", http.StatusForbidden)
			return
		}
		next(w, req)
	}
}

func (r *Router) withClass(next func(http.ResponseWriter, *http.Request, int, *AuthContext)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		auth := authFrom(req)
		if auth == nil {
			http.Redirect(w, req, "/login", http.StatusFound)
			return
		}

		classID, err := strconv.Atoi(req.PathValue("class"))
		if err != nil || !slices.Contains(auth.User.Classes, classID) {
			http.NotFound(w, req)
			return
		}

		if auth.User.Role == "student" {
			class, err := r.store.GetClass(classID)
			if err != nil {
				http.NotFound(w, req)
				return
			}
			activated, err := r.store.HasStudentSubject(auth.User.Username, class.Subject)
			if err != nil {
				telemetry.Error(req.Context(), "class.subject_activation_check_failed", err, "class_id", classID)
				http.Error(w, "Error verificando la activación de la materia", http.StatusInternalServerError)
				return
			}
			if !activated {
				if req.Method == http.MethodGet {
					commonUsers.HandleSubjectActivationRequired(w, req, class.Subject, req.URL.RequestURI())
					return
				}
				http.Error(w, "Activa la materia para continuar", http.StatusForbidden)
				return
			}
		}

		next(w, req, classID, auth)
	}
}

func (r *Router) handleHealth(w http.ResponseWriter, req *http.Request) {
	if err := r.store.DB.PingContext(req.Context()); err != nil {
		http.Error(w, "unhealthy", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte("ok"))
}

func (r *Router) handleSubjectActivationModal(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	commonUsers.HandleSubjectActivationModal(w, req, auth.User)
}

func (r *Router) handleSubjectActivate(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	commonUsers.HandleSubjectActivate(r.store, w, req, auth.User)
}

func (r *Router) handleClassCreateModal(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	commonUsers.HandleClassCreateModal(r.store, w, req, auth.User)
}

func (r *Router) handleClassCreatePost(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	commonUsers.HandleClassCreatePost(r.store, w, req, auth.User)
}

func (r *Router) handleClassJoinModal(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	commonUsers.HandleClassJoinModal(r.store, w, req, auth.User)
}

func (r *Router) handleClassJoinPost(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	commonUsers.HandleClassJoinPost(r.store, w, req, auth.User)
}

func (r *Router) handleClassStudents(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	commonUsers.HandleClassStudents(r.store, w, req, classID, auth.User)
}

func (r *Router) handleClassKickStudent(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	commonUsers.HandleClassKickStudent(r.store, w, req, classID, auth.User)
}

func (r *Router) handleClassRefreshCode(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	commonUsers.HandleClassRefreshCode(r.store, w, req, classID, auth.User)
}

func (r *Router) handleClassDelete(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	commonUsers.HandleClassDelete(r.store, w, req, classID, auth.User)
}

func (r *Router) handleHome(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	if auth.User.Role == "admin" {
		admin.HandleAdminDefault(w, req)
		return
	}

	classes, err := r.store.GetClassesByUsername(auth.User.Username)
	if err != nil {
		telemetry.Error(req.Context(), "home.classes_load_failed", err, "username", auth.User.Username)
		classes = []*models.Class{}
	}

	// Hide the "Recursos" tab for classes with nothing visible to this role.
	hasResources := make(map[int]bool, len(classes))
	if grades, gradesErr := r.store.VisibleAssetGrades(auth.Professor); gradesErr != nil {
		telemetry.Error(req.Context(), "home.assets_availability_failed", gradesErr, "username", auth.User.Username)
	} else {
		for _, class := range classes {
			if _, ok := grades[class.Subject+"\x00"+class.Grade]; ok {
				hasResources[class.Id] = true
			}
		}
	}

	render.RenderWithLayout(w, req, home.Home(classes, auth.Professor, hasResources), body.Home)
}

func (r *Router) handleCalendar(w http.ResponseWriter, req *http.Request) {
	auth := authFrom(req)
	commonUsers.HandleCalendarStudentDefault(r.store, w, req, auth.User.Username, auth.Professor)
}

func assignmentID(w http.ResponseWriter, req *http.Request) (int, bool) {
	id, err := strconv.Atoi(req.PathValue("assignment"))
	if err != nil {
		http.Error(w, "Invalid assignment id", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

func (r *Router) handleAssignmentsDefault(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	commonUsers.HandleAssignmentDefault(r.store, w, req, classID, auth.Professor, auth.User.Username)
}

func (r *Router) handleAssignmentNew(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	commonUsers.HandleAssignmentNew(r.store, w, req, classID, auth.Professor)
}

func (r *Router) handleAssignmentDelete(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	commonUsers.HandleAssignmentDelete(r.store, w, req, classID, auth.Professor)
}

func (r *Router) handleAssignmentUpdate(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	id, ok := assignmentID(w, req)
	if !ok {
		return
	}
	commonUsers.HandleAssignmentUpdate(r.store, r.storage, w, req, classID, id, auth.Professor)
}

func (r *Router) handleAssignmentSubmissions(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	id, ok := assignmentID(w, req)
	if !ok {
		return
	}
	commonUsers.HandleAssignmentSubmissions(r.store, w, req, classID, id, auth.Professor)
}

func (r *Router) handleAssignmentDetail(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	id, ok := assignmentID(w, req)
	if !ok {
		return
	}
	commonUsers.HandleAssignmentDetail(r.store, w, req, classID, auth.Professor, id)
}

func (r *Router) handleAssignmentSubmission(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	id, ok := assignmentID(w, req)
	if !ok {
		return
	}
	commonUsers.HandleAssignmentSubmission(r.store, w, req, classID, id, req.PathValue("username"), auth.User.Username, auth.Professor)
}

func (r *Router) handleSubmissionUpdate(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	id, ok := assignmentID(w, req)
	if !ok {
		return
	}
	commonUsers.HandleSubmissionUpdate(r.store, r.storage, w, req, classID, id, auth.User.Username, auth.Professor)
}

func (r *Router) handleSubmissionGrade(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	id, ok := assignmentID(w, req)
	if !ok {
		return
	}
	commonUsers.HandleSubmissionGrade(r.store, w, req, classID, id, req.PathValue("username"), auth.Professor)
}

func (r *Router) handleEntregas(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	commonUsers.HandleSubmissionDefault(r.store, w, req, classID, auth.Professor, auth.User.Username)
}

func (r *Router) handleAssets(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	generics.HandleAssetsDefault(r.store, w, req, classID, auth.Professor)
}

func (r *Router) handleGetAsset(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	generics.HandleGetAsset(r.store, w, req, classID, req.PathValue("asset"), auth.Professor)
}

func (r *Router) handleAssetPages(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	generics.HandleAssetPages(r.store, r.storage, w, req, classID, req.PathValue("asset"), auth.Professor)
}

func (r *Router) handleAssetPage(w http.ResponseWriter, req *http.Request, classID int, auth *AuthContext) {
	page, err := strconv.Atoi(req.PathValue("page"))
	if err != nil || page < 1 {
		http.NotFound(w, req)
		return
	}
	generics.HandleAssetPageImage(r.store, r.storage, w, req, classID, req.PathValue("asset"), page, auth.Professor)
}

func (r *Router) handleAdminHome(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminDefault(w, req)
}

func (r *Router) handleAdminUserModifyDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminUserModifyDefault(w, req)
}
func (r *Router) handleAdminUserModifySearch(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminUserModifySearch(r.store, w, req)
}
func (r *Router) handleAdminUserModifyUpdate(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminUserModifyUpdate(r.store, w, req)
}
func (r *Router) handleAdminUserDelete(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminUserDelete(r.store, w, req)
}
func (r *Router) handleAdminUserSearchDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminUserSearchDefault(w, req)
}
func (r *Router) handleAdminUserSearchLookUp(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminUserSearchLookUp(r.store, w, req)
}

func (r *Router) handleAdminClassCreateDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminClassCreateDefault(r.store, w, req)
}
func (r *Router) handleAdminClassCreatePost(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminClassCreatePost(r.store, w, req)
}
func (r *Router) handleAdminClassModifyDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminClassModifyDefault(w, req)
}
func (r *Router) handleAdminClassModifySearch(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminClassModifySearch(r.store, w, req)
}
func (r *Router) handleAdminClassModifyUpdate(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminClassModifyUpdate(r.store, w, req)
}
func (r *Router) handleAdminClassModifyRefreshCode(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminClassModifyRefreshCode(r.store, w, req)
}
func (r *Router) handleAdminClassModifyDelete(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminClassModifyDelete(r.store, w, req)
}
func (r *Router) handleAdminClassSearchDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminClassSearchDefault(r.store, w, req)
}
func (r *Router) handleAdminClassSearchLookUp(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminClassSearchLookUp(r.store, w, req)
}

func (r *Router) handleAdminSubjectManagerDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectsManagerDefault(r.store, w, req)
}
func (r *Router) handleAdminSubjectManagerUpdate(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectManagerUpdate(r.store, w, req)
}
func (r *Router) handleAdminSubjectRenameDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectRenameDefault(r.store, w, req)
}
func (r *Router) handleAdminSubjectRenameUpdate(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectRenameUpdate(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesDefault(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesNewModal(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesNewModal(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesCreate(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesCreate(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesBatch(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesBatch(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesBatchExportCSV(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesBatchExportCSV(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesBatchExportPDF(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesBatchExportPDF(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesBatchInvalidate(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesBatchInvalidate(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesBatchReactivate(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesBatchReactivate(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesBatchRename(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesBatchRename(r.store, w, req)
}
func (r *Router) handleAdminSubjectCodesToggle(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSubjectCodesToggle(r.store, w, req)
}
func (r *Router) handleAdminSchoolManagerDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSchoolsManagerDefault(r.store, w, req)
}
func (r *Router) handleAdminSchoolManagerUpdate(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminSchoolManagerUpdate(r.store, w, req)
}

func (r *Router) handleAdminAssetManagerDefault(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminAssetManagerDefault(r.store, w, req)
}
func (r *Router) handleAdminAssetList(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminAssetList(r.store, w, req)
}
func (r *Router) handleAdminAssetUpload(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminAssetManageUpload(r.store, r.storage, w, req)
}
func (r *Router) handleAdminAssetDelete(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminAssetManageDelete(r.store, w, req)
}
func (r *Router) handleAdminAssetVisibility(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminAssetManageVisibility(r.store, w, req)
}
func (r *Router) handleAdminAssetView(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminAssetView(r.store, r.storage, w, req)
}
func (r *Router) handleAdminAssetRefresh(w http.ResponseWriter, req *http.Request) {
	admin.HandleAdminAssetRefresh(r.store, r.storage, w, req)
}

func (r *Router) contentSecurityPolicy() string {
	connectSrc := "'self'"
	if r.storage != nil && r.storage.BaseUrl != "" {
		base := r.storage.BaseUrl
		if !strings.Contains(base, "://") {
			base = "https://" + base
		}
		if parsed, err := url.Parse(base); err == nil && parsed.Host != "" {
			connectSrc += " " + parsed.Scheme + "://" + parsed.Host
		}
	}

	policy := "default-src 'self'; " +
		"base-uri 'self'; " +
		"object-src 'none'; " +
		"frame-ancestors 'none'; " +
		"form-action 'self'; " +
		"img-src 'self' data: https:; " +
		"font-src 'self' data:; " +
		"style-src 'self' 'unsafe-inline'; " +
		// Alpine.js evaluates expressions and the existing app uses a few
		// inline handlers; remove these allowances after the CSP migration.
		"script-src 'self' 'unsafe-inline' 'unsafe-eval' 'wasm-unsafe-eval'; " +
		"worker-src 'self' blob:; " +
		"connect-src " + connectSrc + ";"

	if r.opts.CookieSecure {
		policy += " upgrade-insecure-requests;"
	}
	return policy
}

func (r *Router) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", r.contentSecurityPolicy())
		w.Header().Set("Cache-Control", "no-store")
		if r.opts.CookieSecure {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, req)
	})
}

func (r *Router) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				telemetry.Error(req.Context(), "panic", panicError(rec),
					"method", req.Method,
					"path", req.URL.Path,
				)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, req)
	})
}

func (r *Router) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		token := ""
		if cookie, err := req.Cookie(csrfCookieName); err == nil {
			token = cookie.Value
		}
		if token == "" {
			generated, err := newCSRFToken()
			if err != nil {
				http.Error(w, "Could not initialize session security", http.StatusInternalServerError)
				return
			}
			token = generated
			http.SetCookie(w, &http.Cookie{
				Name:     csrfCookieName,
				Value:    token,
				Path:     "/",
				HttpOnly: false,
				Secure:   r.opts.CookieSecure,
				SameSite: http.SameSiteLaxMode,
			})
		}

		// Login is exempt from the token check so a browser holding an old
		// cached login page can still sign in after an upgrade. Login CSRF is
		// low-impact and the session cookie is SameSite=Lax.
		if isUnsafeMethod(req.Method) && req.URL.Path != "/login" {
			provided := req.Header.Get(csrfHeaderName)
			if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
				http.Error(w, "Invalid CSRF token", http.StatusForbidden)
				return
			}
		}

		next.ServeHTTP(w, req)
	})
}

func isUnsafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

func newCSRFToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
