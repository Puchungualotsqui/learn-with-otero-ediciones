package models

import "strings"

// User is the storage model for an account. Usernames are internal identifiers;
// people sign in with their email address.
type User struct {
	Username              string    `json:"username"`
	PasswordHashed        string    `json:"-"`
	FirstName             string    `json:"first_name"`
	SecondName            string    `json:"second_name"`
	FirstLastName         string    `json:"first_last_name"`
	SecondLastName        string    `json:"second_last_name"`
	Role                  string    `json:"role"`
	PhoneNumber           string    `json:"phone_number"`
	Email                 string    `json:"email"`
	EmailVerified         bool      `json:"email_verified"`
	VerificationCodeHash  string    `json:"-"`
	VerificationExpiresAt string    `json:"-"`
	ResetCodeHash         string    `json:"-"`
	ResetExpiresAt        string    `json:"-"`
	Schools               []*School `json:"schools"` // Hydrated
	Grades                []string  `json:"grades"`  // Hydrated
	Classes               []int     `json:"classes"` // Hydrated
}

// FullName joins the name parts, skipping empty optional parts.
func (u *User) FullName() string {
	return JoinFullName(u.FirstName, u.SecondName, u.FirstLastName, u.SecondLastName)
}

func (u *User) HasSchool(id int) bool {
	for _, school := range u.Schools {
		if school != nil && school.ID == id {
			return true
		}
	}
	return false
}

func (u *User) HasGrade(grade string) bool {
	for _, g := range u.Grades {
		if g == grade {
			return true
		}
	}
	return false
}

// SchoolNames returns the comma-separated names of the user's schools.
func (u *User) SchoolNames() string {
	names := make([]string, 0, len(u.Schools))
	for _, school := range u.Schools {
		if school != nil {
			names = append(names, school.Name)
		}
	}
	return strings.Join(names, ", ")
}

// GradesLabel returns the human-readable list of grades.
func (u *User) GradesLabel() string {
	labels := make([]string, 0, len(u.Grades))
	for _, grade := range u.Grades {
		labels = append(labels, GradeLabel(grade))
	}
	return strings.Join(labels, ", ")
}

// ClassUser is the safe, presentation-only view of a user inside a class.
// Password material must never be serialized into admin pages.
type ClassUser struct {
	Username       string `json:"username"`
	FirstName      string `json:"first_name"`
	SecondName     string `json:"second_name"`
	FirstLastName  string `json:"first_last_name"`
	SecondLastName string `json:"second_last_name"`
	Role           string `json:"role"`
}

func (u *ClassUser) FullName() string {
	return JoinFullName(u.FirstName, u.SecondName, u.FirstLastName, u.SecondLastName)
}

// DisplayName returns the full name, falling back to the username when the
// account has no name parts stored.
func (u *ClassUser) DisplayName() string {
	if name := u.FullName(); name != "" {
		return name
	}
	return u.Username
}

// JoinFullName concatenates non-empty name parts with single spaces.
func JoinFullName(firstName, secondName, firstLastName, secondLastName string) string {
	parts := make([]string, 0, 4)
	for _, part := range []string{firstName, secondName, firstLastName, secondLastName} {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " ")
}

// GradeLabel translates the stored grade key into its display label.
func GradeLabel(grade string) string {
	switch grade {
	case "1primaria":
		return "1° de Primaria"
	case "2primaria":
		return "2° de Primaria"
	case "3primaria":
		return "3° de Primaria"
	case "4primaria":
		return "4° de Primaria"
	case "5primaria":
		return "5° de Primaria"
	case "6primaria":
		return "6° de Primaria"
	case "1secundaria":
		return "1° de Secundaria"
	case "2secundaria":
		return "2° de Secundaria"
	case "3secundaria":
		return "3° de Secundaria"
	case "4secundaria":
		return "4° de Secundaria"
	case "5secundaria":
		return "5° de Secundaria"
	case "6secundaria":
		return "6° de Secundaria"
	default:
		return grade
	}
}

type School struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type Subject struct {
	Name string `json:"name"`
}

const (
	ActivationStateValid   = "valid"
	ActivationStateInvalid = "invalid"
	ActivationStateUsed    = "used"
)

// ActivationBatch groups the one-time activation codes generated for a subject.
type ActivationBatch struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Subject   string `json:"subject"`
	Grade     string `json:"grade"`
	CreatedAt string `json:"created_at"`
	Total     int    `json:"total"`
	Valid     int    `json:"valid"`
	Invalid   int    `json:"invalid"`
	Used      int    `json:"used"`
}

// ActivationCode is a single one-time subject activation code.
type ActivationCode struct {
	ID         int    `json:"id"`
	BatchID    int    `json:"batch_id"`
	Code       string `json:"code"`
	State      string `json:"state"`
	Subject    string `json:"subject"`
	UsedBy     string `json:"used_by"`
	UsedByName string `json:"used_by_name"`
	UsedSchool string `json:"used_school"`
	UsedAt     string `json:"used_at"`
}

// StudentLabel returns the student's full name when available, otherwise the
// stored username.
func (c *ActivationCode) StudentLabel() string {
	if c.UsedByName != "" {
		return c.UsedByName
	}
	return c.UsedBy
}

func ActivationStateLabel(state string) string {
	switch state {
	case ActivationStateValid:
		return "Válido"
	case ActivationStateInvalid:
		return "Inválido"
	case ActivationStateUsed:
		return "Usado"
	default:
		return state
	}
}

type Class struct {
	Id          int      `json:"id"`
	Name        string   `json:"name"`
	StudentName string   `json:"student_name"`
	Description string   `json:"description"`
	Grade       string   `json:"grade"`
	Subject     string   `json:"subject"`
	SchoolID    int      `json:"school_id"`
	Paralelo    string   `json:"paralelo"`
	Code        string   `json:"code"`
	Users       []string `json:"users"` // Hydrated
}

// DisplayName returns the class name appropriate for the viewer. Students see
// the generated name without the school prefix.
func (c *Class) DisplayName(professor bool) string {
	if professor || c.StudentName == "" {
		return c.Name
	}
	return c.StudentName
}

type Assignment struct {
	Id          int      `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Content     []string `json:"content"`  // url to some file // Hydrated
	DueDate     string   `json:"due_date"` // formatted "30/09/2025"
}

type Submission struct {
	Username    string   `json:"username"`
	Description string   `json:"description"`
	Content     []string `json:"content"`      // could be file path or text // Hydrated
	SubmittedAt string   `json:"submitted_at"` // timestamp
	Grade       string   `json:"grade,omitempty"`
}

type Asset struct {
	Name                string `json:"name"`
	OriginalName        string `json:"original_name"`
	Url                 string `json:"url"`
	StudentVisibility   bool   `json:"student_visibility"`
	ProfessorVisibility bool   `json:"professor_visibility"`
}
