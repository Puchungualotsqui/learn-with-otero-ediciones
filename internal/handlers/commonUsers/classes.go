package commonUsers

import (
	"errors"
	"fmt"
	"frontend/database/models"
	"frontend/database/sqlite"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
	"frontend/templates/components/class/classCreateModal"
	"frontend/templates/components/class/classJoinModal"
	"frontend/templates/components/class/classStudents"
	"net/http"
	"strconv"
	"strings"
)

func loadSubjectNames(store *sqlite.Store) ([]string, error) {
	subjects, err := store.ListSubjects()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(subjects))
	for _, subject := range subjects {
		names = append(names, subject.Name)
	}
	return names, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func classGradesForProfessor(user *models.User) []string {
	if len(user.Grades) == 0 {
		return append([]string(nil), sqlite.Grades...)
	}
	allowed := make(map[string]struct{}, len(user.Grades))
	for _, grade := range user.Grades {
		allowed[grade] = struct{}{}
	}
	grades := make([]string, 0, len(user.Grades))
	for _, grade := range sqlite.Grades {
		if _, ok := allowed[grade]; ok {
			grades = append(grades, grade)
		}
	}
	if len(grades) == 0 {
		return append([]string(nil), sqlite.Grades...)
	}
	return grades
}

func renderClassCreateModal(
	w http.ResponseWriter,
	r *http.Request,
	user *models.User,
	subjectNames []string,
	errorMessage string,
	selectedSchoolID int,
	selectedSubject string,
	selectedGrade string,
	paralelo string,
) {
	grades := classGradesForProfessor(user)
	if selectedSchoolID == 0 && len(user.Schools) == 1 && user.Schools[0] != nil {
		selectedSchoolID = user.Schools[0].ID
	}
	if selectedGrade == "" && len(grades) == 1 {
		selectedGrade = grades[0]
	}
	classCreateModal.ClassCreateModal(
		user.Schools,
		subjectNames,
		grades,
		errorMessage,
		selectedSchoolID,
		selectedSubject,
		selectedGrade,
		paralelo,
	).Render(r.Context(), w)
}

func HandleClassCreateModal(store *sqlite.Store, w http.ResponseWriter, r *http.Request, user *models.User) {
	if user.Role != "professor" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	subjectNames, err := loadSubjectNames(store)
	if err != nil {
		telemetry.Error(r.Context(), "class.create.subjects_failed", err)
		http.Error(w, "No se pudieron cargar las materias", http.StatusInternalServerError)
		return
	}
	renderClassCreateModal(w, r, user, subjectNames, "", 0, "", "", "")
}

func HandleClassCreatePost(store *sqlite.Store, w http.ResponseWriter, r *http.Request, user *models.User) {
	if user.Role != "professor" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Error parsing form", http.StatusBadRequest)
		return
	}

	subjectNames, err := loadSubjectNames(store)
	if err != nil {
		telemetry.Error(r.Context(), "class.create.subjects_failed", err)
		http.Error(w, "No se pudieron cargar las materias", http.StatusInternalServerError)
		return
	}

	schoolID, schoolErr := strconv.Atoi(strings.TrimSpace(r.FormValue("school_id")))
	subject := strings.TrimSpace(r.FormValue("subject"))
	grade := strings.TrimSpace(r.FormValue("grade"))
	paralelo := strings.Join(strings.Fields(r.FormValue("paralelo")), " ")

	fail := func(message string) {
		renderClassCreateModal(w, r, user, subjectNames, message, schoolID, subject, grade, paralelo)
	}

	if schoolErr != nil || schoolID <= 0 {
		fail("Selecciona un colegio válido.")
		return
	}
	if !user.HasSchool(schoolID) {
		fail("No tienes acceso a ese colegio.")
		return
	}
	if subject == "" {
		fail("Selecciona una materia.")
		return
	}
	if !containsString(subjectNames, subject) {
		fail("La materia seleccionada no es válida.")
		return
	}
	grades := classGradesForProfessor(user)
	if grade == "" {
		fail("Selecciona un grado.")
		return
	}
	if !containsString(grades, grade) {
		fail("El grado seleccionado no es válido.")
		return
	}
	if len([]rune(paralelo)) > 30 {
		fail("El paralelo no puede tener más de 30 caracteres.")
		return
	}

	class, err := store.CreateClassForProfessor(user.Username, schoolID, subject, grade, paralelo)
	if err != nil {
		telemetry.Error(r.Context(), "class.create.failed", err,
			"username", user.Username, "school_id", schoolID, "subject", subject, "grade", grade)
		fail("No se pudo crear la clase. Intenta de nuevo.")
		return
	}

	telemetry.Event(r.Context(), "class.created",
		"class_id", class.Id,
		"username", user.Username,
		"school_id", schoolID,
		"subject", subject,
		"grade", grade,
	)

	classCreateModal.ClassCodeModal(class.Name, class.Code).Render(r.Context(), w)
}

func HandleClassJoinModal(store *sqlite.Store, w http.ResponseWriter, r *http.Request, user *models.User) {
	if user.Role != "student" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	classJoinModal.ClassJoinModal("", "").Render(r.Context(), w)
}

func HandleClassJoinPost(store *sqlite.Store, w http.ResponseWriter, r *http.Request, user *models.User) {
	if user.Role != "student" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Error parsing form", http.StatusBadRequest)
		return
	}

	code := strings.ToUpper(strings.TrimSpace(r.FormValue("code")))
	fail := func(message string) {
		classJoinModal.ClassJoinModal(message, code).Render(r.Context(), w)
	}

	if code == "" {
		fail("Ingresa el código de la clase.")
		return
	}

	class, err := store.GetClassByCode(code)
	if err != nil {
		if errors.Is(err, sqlite.ErrClassNotFound) {
			fail("No se encontró una clase con ese código.")
			return
		}
		telemetry.Error(r.Context(), "class.join.lookup_failed", err, "username", user.Username)
		fail("No se pudo buscar la clase. Intenta de nuevo.")
		return
	}

	var reasons []string
	if !user.HasGrade(class.Grade) {
		if len(user.Grades) == 0 {
			reasons = append(reasons, fmt.Sprintf("la clase es de %s y no tienes un grado registrado", models.GradeLabel(class.Grade)))
		} else {
			reasons = append(reasons, fmt.Sprintf("la clase es de %s y tu grado es %s", models.GradeLabel(class.Grade), user.GradesLabel()))
		}
	}
	if class.SchoolID > 0 && !user.HasSchool(class.SchoolID) {
		if len(user.Schools) == 0 {
			reasons = append(reasons, "la clase pertenece a otro colegio y no tienes un colegio registrado")
		} else {
			reasons = append(reasons, fmt.Sprintf("la clase pertenece a otro colegio (tu colegio es %s)", user.SchoolNames()))
		}
	}
	if len(reasons) > 0 {
		telemetry.Event(r.Context(), "class.join_rejected",
			"class_id", class.Id,
			"username", user.Username,
			"reasons", len(reasons),
		)
		fail("No puedes unirte porque " + strings.Join(reasons, " y ") + ".")
		return
	}

	already, err := store.ClassHasUser(class.Id, user.Username)
	if err != nil {
		telemetry.Error(r.Context(), "class.join.membership_check_failed", err,
			"class_id", class.Id, "username", user.Username)
		fail("No se pudo unir a la clase. Intenta de nuevo.")
		return
	}
	if !already {
		if err := store.AddUserToClass(class.Id, user.Username); err != nil {
			telemetry.Error(r.Context(), "class.join.failed", err,
				"class_id", class.Id, "username", user.Username)
			fail("No se pudo unir a la clase. Intenta de nuevo.")
			return
		}
		telemetry.Event(r.Context(), "class.joined",
			"class_id", class.Id,
			"username", user.Username,
		)
	}

	classJoinModal.ClassJoinSuccessModal(class.DisplayName(false), already).Render(r.Context(), w)
}

func filterClassStudents(users []*models.ClassUser) []*models.ClassUser {
	students := make([]*models.ClassUser, 0, len(users))
	for _, user := range users {
		if user.Role == "student" {
			students = append(students, user)
		}
	}
	return students
}

func HandleClassStudents(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classID int, user *models.User) {
	if user.Role != "professor" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	class, err := store.GetClass(classID)
	if err != nil {
		telemetry.Error(r.Context(), "class.students.class_load_failed", err, "class_id", classID)
		http.Error(w, "Clase no encontrada", http.StatusNotFound)
		return
	}
	users, err := store.GetClassUsers(classID)
	if err != nil {
		telemetry.Error(r.Context(), "class.students.load_failed", err, "class_id", classID)
		http.Error(w, "No se pudieron cargar los estudiantes", http.StatusInternalServerError)
		return
	}
	render.RenderWithLayout(
		w, r,
		classStudents.ClassStudentsPage(classID, class.Name, class.Code, filterClassStudents(users)),
		body.Home,
	)
}

func renderClassStudentsPanel(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classID int) {
	class, err := store.GetClass(classID)
	if err != nil {
		telemetry.Error(r.Context(), "class.students.class_load_failed", err, "class_id", classID)
		http.Error(w, "Clase no encontrada", http.StatusNotFound)
		return
	}
	users, err := store.GetClassUsers(classID)
	if err != nil {
		telemetry.Error(r.Context(), "class.students.load_failed", err, "class_id", classID)
		http.Error(w, "No se pudieron cargar los estudiantes", http.StatusInternalServerError)
		return
	}
	classStudents.ClassStudentsPanel(
		classID,
		class.Name,
		class.Code,
		filterClassStudents(users),
	).Render(r.Context(), w)
}

func HandleClassKickStudent(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classID int, user *models.User) {
	if user.Role != "professor" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Error parsing form", http.StatusBadRequest)
		return
	}

	username := strings.TrimSpace(r.FormValue("username"))
	if username == "" {
		http.Error(w, "Estudiante no especificado", http.StatusBadRequest)
		return
	}
	if username == user.Username {
		http.Error(w, "No puedes expulsarte a ti mismo", http.StatusBadRequest)
		return
	}

	target, err := store.GetUser(username)
	if err != nil {
		http.Error(w, "Estudiante no encontrado", http.StatusNotFound)
		return
	}
	if target.Role != "student" {
		http.Error(w, "Solo se pueden expulsar estudiantes", http.StatusBadRequest)
		return
	}

	member, err := store.ClassHasUser(classID, username)
	if err != nil {
		telemetry.Error(r.Context(), "class.kick.membership_check_failed", err,
			"class_id", classID, "username", username)
		http.Error(w, "Error verificando la membresía", http.StatusInternalServerError)
		return
	}
	if !member {
		http.Error(w, "El estudiante no pertenece a esta clase", http.StatusNotFound)
		return
	}

	if err := store.RemoveUserFromClass(classID, username); err != nil {
		telemetry.Error(r.Context(), "class.kick.failed", err,
			"class_id", classID, "username", username)
		http.Error(w, "No se pudo expulsar al estudiante", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "class.student_kicked",
		"class_id", classID,
		"username", username,
	)

	renderClassStudentsPanel(store, w, r, classID)
}

func HandleClassDelete(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classID int, user *models.User) {
	if user.Role != "professor" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}

	class, err := store.GetClass(classID)
	if err != nil {
		if errors.Is(err, sqlite.ErrClassNotFound) {
			http.Error(w, "Clase no encontrada", http.StatusNotFound)
			return
		}
		telemetry.Error(r.Context(), "class.delete.load_failed", err, "class_id", classID)
		http.Error(w, "No se pudo cargar la clase", http.StatusInternalServerError)
		return
	}

	if err := store.DeleteClass(classID); err != nil {
		telemetry.Error(r.Context(), "class.delete.failed", err,
			"class_id", classID, "username", user.Username)
		http.Error(w, "No se pudo eliminar la clase", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "class.deleted",
		"class_id", classID,
		"username", user.Username,
		"subject", class.Subject,
		"grade", class.Grade,
	)

	w.Header().Set("HX-Redirect", "/")
	w.WriteHeader(http.StatusOK)
}

func HandleClassRefreshCode(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classID int, user *models.User) {
	if user.Role != "professor" {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}

	if _, err := store.RefreshClassCode(classID); err != nil {
		if errors.Is(err, sqlite.ErrClassNotFound) {
			http.Error(w, "Clase no encontrada", http.StatusNotFound)
			return
		}
		telemetry.Error(r.Context(), "class.refresh_code.failed", err, "class_id", classID)
		http.Error(w, "No se pudo refrescar el código", http.StatusInternalServerError)
		return
	}

	telemetry.Event(r.Context(), "class.code_refreshed", "class_id", classID)
	renderClassStudentsPanel(store, w, r, classID)
}
