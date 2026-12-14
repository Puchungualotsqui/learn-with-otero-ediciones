package commonUsers

import (
	"frontend/database/models"
	"frontend/database/sqlite"
	"frontend/helper"
	"frontend/internal/render"
	"frontend/internal/telemetry"
	"frontend/templates/body"
	"frontend/templates/components/assignment/assignmentDetail"
	"frontend/templates/components/assignment/submissionDetail"
	"frontend/templates/components/assignment/submissionEditor"
	"frontend/templates/components/calendarListProfessor"
	"frontend/templates/components/calendarListStudent"
	"frontend/templates/components/calendarWrapper"
	"frontend/templates/components/panelsContent"
	"frontend/templates/components/swap"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/a-h/templ"
)

func HandleCalendarStudentDefault(store *sqlite.Store, w http.ResponseWriter, r *http.Request, username string, professor bool) {

	now := helper.NowInLaPaz()
	month := int(now.Month())
	year := now.Year()

	if m, err := strconv.Atoi(r.URL.Query().Get("month")); err == nil {
		month = m
	}
	if y, err := strconv.Atoi(r.URL.Query().Get("year")); err == nil {
		year = y
	}

	if month < 1 {
		month = 12
		year--
	} else if month > 12 {
		month = 1
		year++
	}

	user, err := store.GetUser(username)
	if err != nil {
		telemetry.Error(r.Context(), "calendar.user_load_failed", err)
		http.Error(w, "User not found", http.StatusInternalServerError)
		return
	}

	classesByID, err := store.GetClassesByIDs(user.Classes)
	if err != nil {
		telemetry.Error(r.Context(), "calendar.classes_load_failed", err)
		http.Error(w, "Error fetching classes", http.StatusInternalServerError)
		return
	}

	gradesByClass := map[int]map[int]string{}
	if !professor {
		gradesByClass, err = store.ListGradesForUserInClasses(user.Classes, username)
		if err != nil {
			telemetry.Error(r.Context(), "calendar.grades_load_failed", err)
			gradesByClass = map[int]map[int]string{}
		}
	}

	assignmentsByClass, err := store.ListAssignmentsForClasses(user.Classes)
	if err != nil {
		telemetry.Error(r.Context(), "calendar.assignments_load_failed", err)
		http.Error(w, "Error fetching assignments", http.StatusInternalServerError)
		return
	}

	type AssignmentBundle struct {
		Assignment *models.Assignment
		ClassID    string
		ClassName  string
		Grade      string
	}

	bundles := make([]AssignmentBundle, 0)

	activatedSubjects := map[string]bool(nil)
	if !professor {
		activatedSubjects, err = store.ListStudentSubjects(username)
		if err != nil {
			telemetry.Error(r.Context(), "calendar.activations_load_failed", err)
			activatedSubjects = map[string]bool{}
		}
	}

	for _, classID := range user.Classes {
		assignments := assignmentsByClass[classID]

		classModel, ok := classesByID[classID]
		if !ok {
			continue
		}
		if !professor && !activatedSubjects[classModel.Subject] {
			continue
		}

		for _, a := range assignments {
			if a.DueDate == "" {
				continue
			}

			t, err := time.Parse("02/01/2006", a.DueDate)
			if err != nil {
				continue
			}

			if int(t.Month()) != month || t.Year() != year {
				continue
			}

			gradeValue := ""
			if gradesByClass[classID] != nil {
				gradeValue = gradesByClass[classID][a.Id]
			}

			bundles = append(bundles, AssignmentBundle{
				Assignment: a,
				ClassID:    strconv.Itoa(classID),
				ClassName:  classModel.DisplayName(professor),
				Grade:      gradeValue,
			})
		}
	}

	sort.Slice(bundles, func(i, j int) bool {
		t1, _ := time.Parse("02/01/2006", bundles[i].Assignment.DueDate)
		t2, _ := time.Parse("02/01/2006", bundles[j].Assignment.DueDate)
		return t1.After(t2)
	})

	finalAssignments := make([]*models.Assignment, len(bundles))
	finalClassIds := make([]string, len(bundles))
	finalClassNames := make([]string, len(bundles))
	finalGrades := make([]string, len(bundles))

	for i, b := range bundles {
		finalAssignments[i] = b.Assignment
		finalClassIds[i] = b.ClassID
		finalClassNames[i] = b.ClassName
		finalGrades[i] = b.Grade
	}

	parts := make([]templ.Component, 3)
	if professor {
		idsInts, _ := helper.StringsToInts(finalClassIds...)

		parts[0] = calendarListProfessor.CalendarListProfessor(finalAssignments, idsInts, finalClassNames)
		parts[1] = assignmentDetail.AssignmentDetail(nil, swap.Target)
		parts[2] = submissionDetail.SubmissionDetail(nil, "", "", true, swap.Target)
	} else {
		parts[0] = calendarListStudent.CalendarListStudent(finalAssignments, finalClassIds, username, finalGrades, finalClassNames)
		parts[1] = assignmentDetail.AssignmentDetail(nil, swap.Target)
		parts[2] = submissionEditor.SubmissionEditor(nil, 0, 0, "")
	}

	panels := panelsContent.PanelsContent(parts...)
	render.RenderWithLayout(
		w, r,
		calendarWrapper.CalendarWrapper(month, helper.MonthNameES(month), year, panels),
		body.Home,
	)
}
