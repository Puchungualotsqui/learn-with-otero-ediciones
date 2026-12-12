package commonUsers

import (
	"errors"
	"fmt"
	"frontend/database/models"
	"frontend/database/sqlite"
	"frontend/helper"
	"frontend/internal/render"
	"frontend/storage"
	"frontend/templates/body"
	"frontend/templates/components/assignment/assignmentDetail"
	"frontend/templates/components/assignment/assignmentDetailProfessor"
	"frontend/templates/components/assignment/assignmentList"
	"frontend/templates/components/assignment/studentSubmissionSlot"
	"frontend/templates/components/assignment/submissionDetail"
	"frontend/templates/components/assignment/submissionEditor"
	"frontend/templates/components/panelsContent"
	"frontend/templates/components/swap"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/a-h/templ"
)

func HandleSubmissionDefault(
	store *sqlite.Store,
	w http.ResponseWriter,
	r *http.Request,
	classId int,
	professor bool,
	username string,
) {
	if !professor {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}

	assignments, err := store.ListAssignmentsOfClass(classId)
	if err != nil {
		log.Printf("list assignments: %v", err)
		http.Error(w, "Error listing assignments", http.StatusInternalServerError)
		return
	}

	assignments, _ = helper.OrderAssignments(assignments)

	render.RenderWithLayout(
		w, r,
		panelsContent.PanelsContent(
			assignmentList.AssignmentList(
				classId,
				assignments,
				[]string{},
				professor,
				false,
				username,
			),
			assignmentDetailProfessor.AssignmentDetailProfessor(
				classId,
				nil,
				nil,
				false,
				[]string{},
			),
			submissionDetail.SubmissionDetail(
				nil,
				"",
				"",
				professor,
				swap.Target,
			),
		),
		body.Home,
	)
}

func HandleAssignmentSubmissions(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classId, assignmentId int, professor bool) {
	if !professor {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}

	assignment, err := store.GetAssignment(classId, assignmentId)
	if err != nil {
		http.Error(w, "Assignment not found", http.StatusNotFound)
		return
	}

	dateStatus, err := helper.GetDateStatus(assignment.DueDate)
	if err != nil {
		http.Error(w, "Error calculating date status of assignment", http.StatusInternalServerError)
		return
	}

	var submissions []*models.Submission
	if dateStatus.Past {
		submissions, err = store.ListSubmissionsByAssignment(classId, assignmentId)
		if err != nil {
			http.Error(w, "Error listing submissions", http.StatusInternalServerError)
			return
		}
	} else {
		assignment = nil
	}

	fullNameStudents := make([]string, len(submissions))
	for i, submission := range submissions {
		user, err := store.GetUser(submission.Username)
		if err != nil {
			fullNameStudents[i] = submission.Username
			continue
		}
		fullNameStudents[i] = strings.TrimRightFunc(user.FirstName, unicode.IsSpace) + " " + user.LastName
	}

	assignmentDetailProfessor.AssignmentDetailProfessor(
		classId,
		assignment,
		submissions,
		dateStatus.Past,
		fullNameStudents,
	).Render(r.Context(), w)
	submissionDetail.SubmissionDetail(nil, "", "", false, swap.OOB).Render(r.Context(), w)
}

func HandleAssignmentSubmission(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classId, assignmentId int, targetUsername, username string, professor bool) {
	if professor {
		submission, err := store.GetSubmission(classId, assignmentId, targetUsername)
		if err != nil {
			http.Error(w, "Submission not found", http.StatusNotFound)
			return
		}
		submissionDetail.SubmissionDetail(
			submission,
			strconv.Itoa(classId),
			strconv.Itoa(assignmentId),
			true,
			swap.OOB,
		).Render(r.Context(), w)
		return
	}

	if username != targetUsername {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}

	assignment, err := store.GetAssignment(classId, assignmentId)
	if err != nil {
		http.Error(w, "Assignment not found", http.StatusNotFound)
		return
	}

	submission, err := store.EnsureSubmission(classId, assignmentId, username)
	if err != nil {
		http.Error(w, "Submission not found", http.StatusNotFound)
		return
	}

	status, err := helper.GetDateStatus(assignment.DueDate)
	if err != nil {
		http.Error(w, "Invalid due date", http.StatusBadRequest)
		return
	}

	var detailWindow templ.Component
	if !status.Past {
		detailWindow = submissionEditor.SubmissionEditor(submission, classId, assignmentId, assignment.Title)
	} else {
		detailWindow = submissionDetail.SubmissionDetail(
			submission,
			strconv.Itoa(classId),
			strconv.Itoa(assignmentId),
			false,
			swap.OOB,
		)
	}
	assignmentDetailWindow := assignmentDetail.AssignmentDetail(assignment, swap.OOB)

	detailWindow.Render(r.Context(), w)
	assignmentDetailWindow.Render(r.Context(), w)
}

func HandleSubmissionGrade(store *sqlite.Store, w http.ResponseWriter, r *http.Request, classId, assignmentId int, targetUsername string, professor bool) {
	if !professor {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}

	grade := r.FormValue("grade")

	submission, err := store.GradeSubmission(classId, assignmentId, targetUsername, grade)
	if err != nil {
		http.Error(w, "Invalid grade", http.StatusBadRequest)
		return
	}

	user, err := store.GetUser(submission.Username)
	if err != nil {
		http.Error(w, "User not found", http.StatusNotFound)
		return
	}

	fullName := strings.TrimRightFunc(user.FirstName, unicode.IsSpace) + " " + user.LastName

	studentSubmissionSlot.StudentSubmissionSlot(classId, assignmentId, submission, fullName).Render(r.Context(), w)
}

// HandleSubmissionUpdate updates a submission based on form data (HTMX-friendly).
func HandleSubmissionUpdate(store *sqlite.Store, storage *storage.B2Storage, w http.ResponseWriter, r *http.Request, classId, assignmentId int, username string, professor bool) {
	if professor {
		http.Error(w, "Not allowed", http.StatusForbidden)
		return
	}
	if username == "" {
		http.Error(w, "Missing submission username", http.StatusBadRequest)
		return
	}

	assignment, err := store.GetAssignment(classId, assignmentId)
	if err != nil {
		http.Error(w, "Assignment not found", http.StatusNotFound)
		return
	}

	status, err := helper.GetDateStatus(assignment.DueDate)
	if err != nil {
		http.Error(w, "Invalid due date", http.StatusBadRequest)
		return
	}
	if status.Past {
		http.Error(w, "The submission deadline has passed", http.StatusForbidden)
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

	description := r.FormValue("description")
	keep := r.Form["keep[]"]
	uploads := r.MultipartForm.File["uploads"]

	submissionModel, err := store.EnsureSubmission(classId, assignmentId, username)
	if err != nil {
		http.Error(w, "Submission not found", http.StatusNotFound)
		return
	}

	existing := make(map[string]struct{}, len(submissionModel.Content))
	for _, value := range submissionModel.Content {
		existing[value] = struct{}{}
	}

	keepSet := make(map[string]struct{}, len(keep))
	newContent := make([]string, 0, len(keep)+len(uploads))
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

	prefix := fmt.Sprintf("submissions/%d/%d/", classId, assignmentId)
	for _, oldURL := range submissionModel.Content {
		if _, kept := keepSet[oldURL]; kept {
			continue
		}
		if err := storage.DeleteFileWithin(r.Context(), oldURL, prefix); err != nil {
			log.Printf("delete submission file %s: %v", oldURL, err)
		}
	}

	// Keep each student's uploads in a separate folder so two students can
	// upload the same filename without overwriting each other.
	userSegment := helper.StorageSegment(username)
	for _, f := range uploads {
		file, err := f.Open()
		if err != nil {
			http.Error(w, "Failed to open uploaded file", http.StatusInternalServerError)
			return
		}

		safeName := helper.NormalizeFilename(f.Filename)
		key := fmt.Sprintf("submissions/%d/%d/%s/%s", classId, assignmentId, userSegment, safeName)

		_ = storage.DeleteFile(r.Context(), key)

		fileURL, err := storage.UploadFile(r.Context(), key, file)
		_ = file.Close()
		if err != nil {
			log.Printf("upload submission file %s: %v", f.Filename, err)
			http.Error(w, "Failed to upload file", http.StatusInternalServerError)
			return
		}

		newContent = append(newContent, fileURL)
	}

	submissionModel.Description = description
	submissionModel.Content = newContent
	submissionModel.SubmittedAt = helper.NowInLaPaz().Format(time.RFC3339)

	if err := store.UpsertSubmission(classId, assignmentId, submissionModel); err != nil {
		log.Printf("save submission: %v", err)
		http.Error(w, "Failed to save submission", http.StatusInternalServerError)
		return
	}

	submissionEditor.SubmissionEditor(submissionModel, classId, assignmentId, assignment.Title).Render(r.Context(), w)
}
