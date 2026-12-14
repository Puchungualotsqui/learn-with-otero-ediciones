package helper

import (
	"frontend/database/models"
	"sort"
	"time"
)

var laPazLocation = func() *time.Location {
	loc, err := time.LoadLocation("America/La_Paz")
	if err != nil {
		// Bolivia has no DST; a fixed offset keeps date logic usable even when
		// tzdata is unavailable.
		return time.FixedZone("America/La_Paz", -4*60*60)
	}
	return loc
}()

// LaPazLocation returns the location used for all academic dates.
func LaPazLocation() *time.Location {
	return laPazLocation
}

func NowInLaPaz() time.Time {
	return time.Now().In(laPazLocation)
}

func TodayString() string {
	return NowInLaPaz().Format("02/01/2006")
}

// FormatStoredDateTime converts a stored RFC3339 timestamp into the local
// La Paz display format. Unknown or empty values are returned unchanged.
func FormatStoredDateTime(value string) string {
	if value == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return value
	}
	return t.In(laPazLocation).Format("02/01/2006 15:04")
}

// DateStatus represents how far we are from a due date.
type DateStatus struct {
	Past     bool // true if due date already passed (after end of that day)
	DaysLeft int  // number of full days left (negative if past)
}

// GetDateStatus returns whether a date has passed and how many days remain.
// Dates are compared as calendar days in La Paz, not as UTC instants.
func GetDateStatus(dueDate string) (DateStatus, error) {
	due, err := time.ParseInLocation("02/01/2006", dueDate, laPazLocation)
	if err != nil {
		return DateStatus{}, err
	}

	now := NowInLaPaz()
	dueDay := time.Date(due.Year(), due.Month(), due.Day(), 0, 0, 0, 0, laPazLocation)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, laPazLocation)

	daysLeft := int(dueDay.Sub(today).Hours() / 24)
	past := dueDay.Before(today)

	return DateStatus{Past: past, DaysLeft: daysLeft}, nil
}

// OrderAssignments sorts assignments by due date, newest first.
func OrderAssignments(assignments []*models.Assignment) ([]*models.Assignment, error) {
	layout := "02/01/2006"

	sort.Slice(assignments, func(i, j int) bool {
		dateI, errI := time.ParseInLocation(layout, assignments[i].DueDate, laPazLocation)
		dateJ, errJ := time.ParseInLocation(layout, assignments[j].DueDate, laPazLocation)

		// handle invalid dates gracefully
		if errI != nil || errJ != nil {
			return assignments[i].DueDate > assignments[j].DueDate
		}

		return dateI.After(dateJ)
	})

	return assignments, nil
}
