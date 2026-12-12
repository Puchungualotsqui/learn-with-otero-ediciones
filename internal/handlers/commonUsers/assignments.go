package commonUsers

import (
	"errors"
	"fmt"
	"frontend/database/sqlite"
	"frontend/helper"
	"frontend/internal/render"
	"frontend/storage"
	"frontend/templates/body"
	"frontend/templates/components/assignment/assignmentDetail"
	"frontend/templates/components/assignment/assignmentEditor"
	"frontend/templates/components/assignment/assignmentList"
	"frontend/templates/components/assignment/assignmentSlotProfessor"
	"frontend/templates/components/assignment/submissionEditor"
	"frontend/templates/components/panelsContent"
	"frontend/templates/components/swap"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/a-h/templ"
)

const maxUploadSize = 100 << 20

func HandleAssignmentDefault(
	store *sqlite.Store,
	w http.ResponseWriter,
	r *http.Request,
	classId int,
	professor bool,
	username string,
) {
	assignments, err := store.ListAssignmentsOfClass(classId)
	if err != nil {
		log.Printf("list assignments: %v", err)
		http.Error(w, "Error listing assignments", http.StatusInternalServerError)
		return
	}

	assignments, _ = helper.OrderAssignments(assignments)

	var panels []templ.Component
	grades := []string{}

	if professor {
		panels = make([]templ.Component, 2)
		panels[0] = assignmentList.AssignmentList(classId, assignments, grades, professor, professor, username)
		panels[1] = assignmentEditor.AssignmentEditor(nil, classId, swap.Target)
	} else {
		panels = make([]templ.Component, 3)
		grades = make([]string, len(assignments))

		for i, assignment := range assignments {
			submission, err := store.EnsureSubmission(classId, assignment.Id, username)
			if err != nil {
				grades[i] = ""
			} else {
				grades[i] = submission.Grade
			}
		}

		panels[0] = assignmentList.AssignmentList(classId, assignments, grades, professor, professor, username)
		panels[1] = assignmentDetail.AssignmentDetail(nil, swap.Target)
		panels[2] = submissionEditor.SubmissionEditor(nil, classId, 0, "")
	}

	render.RenderWithLayout(
		w, r,
		panelsContent.PanelsContent(panels...),
		body.Home,
	)
}

func HandleAssignmentDetail(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classId int, professor bool, assignmentID int) {
	if !professor {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}

	assignmentModel, err := store.GetAssignment(classId, assignmentID)
	if err != nil || assignmentModel == nil {
		http.Error(w, "Assignment not found", http.StatusNotFound)
		return
	}

	assignmentEditor.AssignmentEditor(assignmentModel, classId, swap.Target).Render(r.Context(), w)
}

// HandleAssignmentNew creates a blank assignment for a class and renders the edit form.
func HandleAssignmentNew(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classId int, professor bool) {
	if !professor {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}

	newAssignment, err := store.CreateAssignment(
		classId,
		"Nuevo título",
		"",
		helper.TodayString(),
	)
	if err != nil {
		log.Printf("create assignment: %v", err)
		http.Error(w, "Failed to create assignment", http.StatusInternalServerError)
		return
	}

	fmt.Fprintf(w, `<div hx-swap-oob="beforeend:#assignments-list">`)
	assignmentSlotProfessor.AssignmentSlotProfessor(classId, newAssignment, true, "").Render(r.Context(), w)
	fmt.Fprint(w, `</div>`)

	assignmentEditor.AssignmentEditor(newAssignment, classId, swap.Target).Render(r.Context(), w)
}

// HandleAssignmentUpdate updates an assignment based on form data (HTMX-friendly).
func HandleAssignmentUpdate(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request, classId int, assignmentID int, professor bool) {
	if !professor {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Upload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Failed to parse form", http.StatusBadRequest)
		return
	}

	title := r.FormValue("title")
	description := r.FormValue("description")
	dueDateGross := r.FormValue("due_date")

	var dueDate string
	if t, err := time.Parse("2006-01-02", dueDateGross); err == nil {
		dueDate = t.Format("02/01/2006")
	} else if t, err := time.Parse("02/01/2006", dueDateGross); err == nil {
		dueDate = t.Format("02/01/2006")
	} else {
		dueDate = dueDateGross
	}

	assignmentModel, err := store.GetAssignment(classId, assignmentID)
	if err != nil || assignmentModel == nil {
		http.Error(w, "Assignment not found", http.StatusNotFound)
		return
	}

	existing := make(map[string]struct{}, len(assignmentModel.Content))
	for _, value := range assignmentModel.Content {
		existing[value] = struct{}{}
	}

	keep := r.Form["keep[]"]
	keepSet := make(map[string]struct{}, len(keep))
	newContent := make([]string, 0, len(keep)+len(r.MultipartForm.File["uploads"]))
	for _, value := range keep {
		if _, ok := existing[value]; !ok {
			continue
		}
		if _, duplicate := keepSet[value]; duplicate {
			continue
		}
		keepSet[value] = struct{}{}
		newContent = append(newContent, value)
	}

	prefix := fmt.Sprintf("assignments/%d/", assignmentModel.Id)
	for _, oldURL := range assignmentModel.Content {
		if _, kept := keepSet[oldURL]; kept {
			continue
		}
		if err := storage.DeleteFileWithin(r.Context(), oldURL, prefix); err != nil {
			log.Printf("delete assignment file %s: %v", oldURL, err)
		}
	}

	for _, f := range r.MultipartForm.File["uploads"] {
		file, err := f.Open()
		if err != nil {
			http.Error(w, "Failed to open uploaded file", http.StatusInternalServerError)
			return
		}

		safeName := helper.NormalizeFilename(f.Filename)
		key := fmt.Sprintf("assignments/%d/%s", assignmentModel.Id, safeName)

		_ = storage.DeleteFile(r.Context(), key)

		fileURL, err := storage.UploadFile(r.Context(), key, file)
		_ = file.Close()
		if err != nil {
			log.Printf("upload assignment file %s: %v", f.Filename, err)
			http.Error(w, "Failed to upload file", http.StatusInternalServerError)
			return
		}

		newContent = append(newContent, fileURL)
	}

	assignmentModel.Title = title
	assignmentModel.Description = description
	assignmentModel.DueDate = dueDate
	assignmentModel.Content = newContent

	if err := store.UpdateAssignment(classId, assignmentModel); err != nil {
		log.Printf("update assignment: %v", err)
		http.Error(w, "Failed to save assignment", http.StatusInternalServerError)
		return
	}

	assignmentSlotProfessor.AssignmentSlotProfessor(classId, assignmentModel, true, "").Render(r.Context(), w)
	assignmentEditor.AssignmentEditor(assignmentModel, classId, swap.OOB).Render(r.Context(), w)
}

func HandleAssignmentDelete(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request, classId int, professor bool) {
	if !professor {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}

	idStr := r.URL.Query().Get("id")
	if idStr == "" {
		http.Error(w, "Missing assignment id", http.StatusBadRequest)
		return
	}

	assignmentId, err := strconv.Atoi(idStr)
	if err != nil {
		http.Error(w, "Invalid assignment id", http.StatusBadRequest)
		return
	}

	assignmentModel, err := store.GetAssignment(classId, assignmentId)
	if err != nil || assignmentModel == nil {
		http.Error(w, "Assignment not found", http.StatusNotFound)
		return
	}

	prefix := fmt.Sprintf("assignments/%d/", assignmentModel.Id)
	for _, url := range assignmentModel.Content {
		if err := storage.DeleteFileWithin(r.Context(), url, prefix); err != nil {
			log.Printf("delete assignment file %s: %v", url, err)
		}
	}

	if err := store.DeleteAssignment(classId, assignmentId); err != nil {
		http.Error(w, "Failed to delete assignment", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<div hx-swap-oob="innerHTML:#assignment-detail"></div>`)
}
