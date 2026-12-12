package models

type User struct {
	Username          string `json:"username"`
	PasswordHashed    string `json:"-"`
	PasswordNotHashed string `json:"-"` // recoverable password, never serialize this model
	FirstName         string `json:"first_name"`
	LastName          string `json:"last_name"`
	School            string `json:"school"`
	Grade             string `json:"grade"`
	Role              string `json:"role"`
	PhoneNumber       string `json:"phone_number"`
	Email             string `json:"email"`
	Classes           []int  `json:"classes"` // Hydrated
}

// ClassUser is the safe, presentation-only view of a user inside a class.
// Password material must never be serialized into admin pages.
type ClassUser struct {
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Role      string `json:"role"`
}

type Subject struct {
	Name string `json:"name"`
}

type Class struct {
	Id          int      `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Grade       string   `json:"grade"`
	Subject     string   `json:"subject"`
	Users       []string `json:"users"` // Hydrated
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
