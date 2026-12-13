package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
	"frontend/auth"
	"frontend/database/models"
	"slices"
	"strings"
	"time"
)

var (
	ErrEmailInUse     = errors.New("email already registered")
	ErrProfileInvalid = errors.New("invalid user profile")
)

// NewUser describes a trusted account creation (initial admin and demo data).
type NewUser struct {
	Username       string
	PlainPassword  string
	FirstName      string
	SecondName     string
	FirstLastName  string
	SecondLastName string
	Role           string
	PhoneNumber    string
	Email          string
	SchoolIDs      []int
	Grades         []string
}

// RegistrationInput describes a self-registration. The account is created
// unverified and the caller stores a hashed verification code.
type RegistrationInput struct {
	NewUser
	VerificationCodeHash  string
	VerificationExpiresAt time.Time
}

// UserUpdate is the administrator-editable profile.
type UserUpdate struct {
	FirstName      string
	SecondName     string
	FirstLastName  string
	SecondLastName string
	Role           string
	PhoneNumber    string
	Email          string
	SchoolIDs      []int
	Grades         []string
}

func (s *Store) CreateUser(input NewUser) (*models.User, error) {
	return s.createUser(input, "", time.Time{}, true)
}

// RegisterPendingUser creates an unverified account, or refreshes the profile
// and verification code of an existing unverified account with the same email.
func (s *Store) RegisterPendingUser(input RegistrationInput) (*models.User, error) {
	return s.createUser(input.NewUser, input.VerificationCodeHash, input.VerificationExpiresAt, false)
}

func (s *Store) createUser(input NewUser, codeHash string, codeExpires time.Time, verified bool) (*models.User, error) {
	passwordHash, err := hashNewPassword(input.PlainPassword)
	if err != nil {
		return nil, err
	}

	email := strings.ToLower(strings.TrimSpace(input.Email))
	firstName := strings.TrimSpace(input.FirstName)
	secondName := strings.TrimSpace(input.SecondName)
	firstLastName := strings.TrimSpace(input.FirstLastName)
	secondLastName := strings.TrimSpace(input.SecondLastName)
	role := strings.TrimSpace(input.Role)
	phone := strings.TrimSpace(input.PhoneNumber)
	schoolIDs := normalizeSchoolIDs(input.SchoolIDs)
	grades := normalizeGrades(input.Grades)

	if email == "" {
		return nil, fmt.Errorf("%w: email is required", ErrProfileInvalid)
	}
	if firstName == "" || firstLastName == "" {
		return nil, fmt.Errorf("%w: first name and first last name are required", ErrProfileInvalid)
	}
	if err := validateUserProfile(role, schoolIDs, grades); err != nil {
		return nil, err
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	username := strings.TrimSpace(input.Username)
	existingUsername := ""
	var existingVerified int
	lookupErr := tx.QueryRow(`
		SELECT username, email_verified
		FROM users
		WHERE LOWER(email) = LOWER(?)
	`, email).Scan(&existingUsername, &existingVerified)

	switch {
	case lookupErr == nil:
		if existingVerified == 1 || verified {
			return nil, ErrEmailInUse
		}
		// Refresh a pending registration instead of failing it.
		username = existingUsername
		if _, err := tx.Exec(`
			UPDATE users
			SET password_hashed = ?, password_not_hashed = '', first_name = ?, second_name = ?,
				first_last_name = ?, second_last_name = ?, role = ?,
				phone_number = ?, email = ?, email_verified = 0,
				verification_code_hash = ?, verification_expires_at = ?
			WHERE username = ?
		`, passwordHash, firstName, secondName, firstLastName, secondLastName,
			role, phone, email, codeHash, formatTime(codeExpires), username); err != nil {
			return nil, fmt.Errorf("refresh pending user: %w", err)
		}
	case errors.Is(lookupErr, sql.ErrNoRows):
		if username == "" {
			username, err = generateUsernameTx(tx, email)
			if err != nil {
				return nil, err
			}
		}
		verifiedValue := 0
		if verified {
			verifiedValue = 1
		}
		if _, err := tx.Exec(`
			INSERT INTO users (
				username, password_hashed, password_not_hashed,
				first_name, second_name, first_last_name, second_last_name,
				role, phone_number, email, email_verified,
				verification_code_hash, verification_expires_at
			) VALUES (?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, username, passwordHash, firstName, secondName, firstLastName, secondLastName,
			role, phone, email, verifiedValue, codeHash, formatTime(codeExpires)); err != nil {
			return nil, fmt.Errorf("insert user: %w", err)
		}
	default:
		return nil, fmt.Errorf("lookup user by email: %w", lookupErr)
	}

	if err := replaceUserSchoolsTx(tx, username, schoolIDs); err != nil {
		return nil, err
	}
	if err := replaceUserGradesTx(tx, username, grades); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	user, err := s.GetUser(username)
	if err != nil {
		return nil, err
	}
	return user, nil
}

func hashNewPassword(plainPassword string) (string, error) {
	plainPassword = strings.TrimSpace(plainPassword)
	if plainPassword == "" {
		generated, err := auth.GenerateRandomPassword(10)
		if err != nil {
			return "", fmt.Errorf("generate password: %w", err)
		}
		plainPassword = generated
	}
	hashed, err := auth.HashPassword(plainPassword)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return hashed, nil
}

func validateUserProfile(role string, schoolIDs []int, grades []string) error {
	switch role {
	case "student":
		if len(schoolIDs) != 1 || len(grades) != 1 {
			return fmt.Errorf("%w: students must select exactly one school and one grade", ErrProfileInvalid)
		}
	case "professor":
		if len(schoolIDs) == 0 || len(grades) == 0 {
			return fmt.Errorf("%w: professors must select at least one school and one grade", ErrProfileInvalid)
		}
	case "admin":
		// Administrators are not tied to a school or grade.
	default:
		return fmt.Errorf("%w: unknown role %q", ErrProfileInvalid, role)
	}

	for _, grade := range grades {
		if !slices.Contains(Grades, grade) {
			return fmt.Errorf("%w: unknown grade %q", ErrProfileInvalid, grade)
		}
	}
	return nil
}

func normalizeSchoolIDs(ids []int) []int {
	result := make([]int, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !slices.Contains(result, id) {
			result = append(result, id)
		}
	}
	slices.Sort(result)
	return result
}

func normalizeGrades(grades []string) []string {
	result := make([]string, 0, len(grades))
	for _, grade := range grades {
		grade = strings.TrimSpace(grade)
		if grade != "" && !slices.Contains(result, grade) {
			result = append(result, grade)
		}
	}
	slices.Sort(result)
	return result
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func replaceUserSchoolsTx(tx *sql.Tx, username string, schoolIDs []int) error {
	if _, err := tx.Exec(`DELETE FROM user_schools WHERE username = ?`, username); err != nil {
		return fmt.Errorf("clear user schools: %w", err)
	}
	for _, id := range schoolIDs {
		if _, err := tx.Exec(`INSERT INTO user_schools (username, school_id) VALUES (?, ?)`, username, id); err != nil {
			return fmt.Errorf("assign school %d: %w", id, err)
		}
	}
	return nil
}

func replaceUserGradesTx(tx *sql.Tx, username string, grades []string) error {
	if _, err := tx.Exec(`DELETE FROM user_grades WHERE username = ?`, username); err != nil {
		return fmt.Errorf("clear user grades: %w", err)
	}
	for _, grade := range grades {
		if _, err := tx.Exec(`INSERT INTO user_grades (username, grade) VALUES (?, ?)`, username, grade); err != nil {
			return fmt.Errorf("assign grade %q: %w", grade, err)
		}
	}
	return nil
}

func (s *Store) GetUser(username string) (*models.User, error) {
	return s.getUserWhere(`username = ?`, username)
}

func (s *Store) GetUserByEmail(email string) (*models.User, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return nil, fmt.Errorf("user not found")
	}
	return s.getUserWhere(`LOWER(email) = LOWER(?)`, email)
}

// GetUserByIdentifier accepts either the internal username or the email.
func (s *Store) GetUserByIdentifier(identifier string) (*models.User, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return nil, fmt.Errorf("user not found")
	}
	return s.getUserWhere(`(username = ? OR LOWER(email) = LOWER(?))`, identifier, identifier)
}

func (s *Store) getUserWhere(where string, args ...any) (*models.User, error) {
	row := s.DB.QueryRow(`
		SELECT username, password_hashed,
		       first_name, second_name, first_last_name, second_last_name,
		       role, phone_number, email, email_verified,
		       verification_code_hash, verification_expires_at,
		       reset_code_hash, reset_expires_at
		FROM users
		WHERE `+where, args...)

	var u models.User
	var emailVerified int
	err := row.Scan(
		&u.Username, &u.PasswordHashed,
		&u.FirstName, &u.SecondName, &u.FirstLastName, &u.SecondLastName,
		&u.Role, &u.PhoneNumber, &u.Email, &emailVerified,
		&u.VerificationCodeHash, &u.VerificationExpiresAt,
		&u.ResetCodeHash, &u.ResetExpiresAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("user not found")
		}
		return nil, err
	}
	u.EmailVerified = emailVerified == 1

	schools, err := s.GetUserSchools(u.Username)
	if err != nil {
		return nil, err
	}
	u.Schools = schools

	grades, err := s.GetUserGrades(u.Username)
	if err != nil {
		return nil, err
	}
	u.Grades = grades

	classRows, err := s.DB.Query(`
		SELECT class_id
		FROM class_users
		WHERE username = ?
		ORDER BY class_id
	`, u.Username)
	if err != nil {
		return nil, err
	}
	defer classRows.Close()

	for classRows.Next() {
		var classID int
		if err := classRows.Scan(&classID); err != nil {
			return nil, err
		}
		u.Classes = append(u.Classes, classID)
	}
	if err := classRows.Err(); err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) DeleteUser(username string) error {
	res, err := s.DB.Exec(`
		DELETE FROM users
		WHERE username = ?
	`, username)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}

	rowsAffected, err := res.RowsAffected()
	if err == nil && rowsAffected == 0 {
		return fmt.Errorf("user not found")
	}

	return nil
}

func (s *Store) UserExists(username string) (bool, error) {
	var count int
	err := s.DB.QueryRow(`
		SELECT COUNT(*)
		FROM users
		WHERE username = ?
	`, username).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("check user exists: %w", err)
	}
	return count > 0, nil
}

func (s *Store) GetClassUsers(classID int) ([]*models.ClassUser, error) {
	rows, err := s.DB.Query(`
		SELECT u.username, u.first_name, u.second_name,
		       u.first_last_name, u.second_last_name, u.role
		FROM class_users cu
		JOIN users u ON u.username = cu.username
		WHERE cu.class_id = ?
		ORDER BY u.first_name, u.first_last_name, u.username
	`, classID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	users := make([]*models.ClassUser, 0)
	for rows.Next() {
		var u models.ClassUser
		if err := rows.Scan(&u.Username, &u.FirstName, &u.SecondName,
			&u.FirstLastName, &u.SecondLastName, &u.Role); err != nil {
			return nil, err
		}
		users = append(users, &u)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return users, nil
}

// generateUsernameTx derives a unique internal username from the email local
// part. It is only used internally; people log in with their email.
func generateUsernameTx(tx *sql.Tx, email string) (string, error) {
	local := email
	if at := strings.IndexByte(local, '@'); at >= 0 {
		local = local[:at]
	}

	var base strings.Builder
	for _, r := range strings.ToLower(local) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			base.WriteRune(r)
		}
	}
	name := strings.Trim(base.String(), "._-")
	if name == "" {
		name = "user"
	}

	username := name
	for suffix := 2; ; suffix++ {
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE username = ?`, username).Scan(&count); err != nil {
			return "", fmt.Errorf("check username: %w", err)
		}
		if count == 0 {
			return username, nil
		}
		username = fmt.Sprintf("%s%d", name, suffix)
	}
}

func (s *Store) UpdateUser(username string, update UserUpdate) error {
	role := strings.TrimSpace(update.Role)
	email := strings.ToLower(strings.TrimSpace(update.Email))
	schoolIDs := normalizeSchoolIDs(update.SchoolIDs)
	grades := normalizeGrades(update.Grades)

	if email == "" {
		return fmt.Errorf("%w: email is required", ErrProfileInvalid)
	}
	if err := validateUserProfile(role, schoolIDs, grades); err != nil {
		return err
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var duplicate int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM users WHERE LOWER(email) = LOWER(?) AND username <> ?
	`, email, username).Scan(&duplicate); err != nil {
		return fmt.Errorf("check email: %w", err)
	}
	if duplicate > 0 {
		return ErrEmailInUse
	}

	res, err := tx.Exec(`
		UPDATE users
		SET first_name = ?, second_name = ?, first_last_name = ?,
			second_last_name = ?, role = ?, phone_number = ?, email = ?
		WHERE username = ?
	`, strings.TrimSpace(update.FirstName), strings.TrimSpace(update.SecondName),
		strings.TrimSpace(update.FirstLastName), strings.TrimSpace(update.SecondLastName),
		role, strings.TrimSpace(update.PhoneNumber), email, username)
	if err != nil {
		return fmt.Errorf("update user: %w", err)
	}
	rowsAffected, err := res.RowsAffected()
	if err == nil && rowsAffected == 0 {
		return fmt.Errorf("user not found")
	}

	if err := replaceUserSchoolsTx(tx, username, schoolIDs); err != nil {
		return err
	}
	if err := replaceUserGradesTx(tx, username, grades); err != nil {
		return err
	}
	return tx.Commit()
}

// SetVerificationCode replaces the pending email verification code.
func (s *Store) SetVerificationCode(username, codeHash string, expires time.Time) error {
	res, err := s.DB.Exec(`
		UPDATE users
		SET verification_code_hash = ?, verification_expires_at = ?
		WHERE username = ?
	`, codeHash, formatTime(expires), username)
	if err != nil {
		return fmt.Errorf("set verification code: %w", err)
	}
	if rows, err := res.RowsAffected(); err == nil && rows == 0 {
		return fmt.Errorf("user not found")
	}
	return nil
}

func (s *Store) MarkEmailVerified(username string) error {
	res, err := s.DB.Exec(`
		UPDATE users
		SET email_verified = 1, verification_code_hash = '', verification_expires_at = ''
		WHERE username = ?
	`, username)
	if err != nil {
		return fmt.Errorf("mark email verified: %w", err)
	}
	if rows, err := res.RowsAffected(); err == nil && rows == 0 {
		return fmt.Errorf("user not found")
	}
	return nil
}

// SetPasswordResetCode stores a hashed password reset code for a verified user.
func (s *Store) SetPasswordResetCode(username, codeHash string, expires time.Time) error {
	res, err := s.DB.Exec(`
		UPDATE users
		SET reset_code_hash = ?, reset_expires_at = ?
		WHERE username = ?
	`, codeHash, formatTime(expires), username)
	if err != nil {
		return fmt.Errorf("set reset code: %w", err)
	}
	if rows, err := res.RowsAffected(); err == nil && rows == 0 {
		return fmt.Errorf("user not found")
	}
	return nil
}

// ResetPassword replaces the password hash, clears the reset code and revokes
// every existing session for the account.
func (s *Store) ResetPassword(username, plainPassword string) error {
	passwordHash, err := hashNewPassword(plainPassword)
	if err != nil {
		return err
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`
		UPDATE users
		SET password_hashed = ?, password_not_hashed = '',
			reset_code_hash = '', reset_expires_at = ''
		WHERE username = ?
	`, passwordHash, username)
	if err != nil {
		return fmt.Errorf("reset password: %w", err)
	}
	if rows, err := res.RowsAffected(); err == nil && rows == 0 {
		return fmt.Errorf("user not found")
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE username = ?`, username); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	return tx.Commit()
}

func (s *Store) SearchUsers(query, role, grade, school, email, phone string, classID *int) ([]*models.User, error) {
	baseQuery := `
		SELECT DISTINCT
			u.username,
			u.first_name,
			u.second_name,
			u.first_last_name,
			u.second_last_name,
			u.role,
			u.phone_number,
			u.email
		FROM users u
	`
	args := make([]any, 0)
	conditions := make([]string, 0)

	if classID != nil {
		baseQuery += ` JOIN class_users cu ON cu.username = u.username `
		conditions = append(conditions, `cu.class_id = ?`)
		args = append(args, *classID)
	}

	if query != "" {
		q := "%" + strings.ToLower(strings.TrimSpace(query)) + "%"
		conditions = append(conditions, `
			(
				LOWER(u.username) LIKE ?
				OR LOWER(u.email) LIKE ?
				OR LOWER(u.first_name) LIKE ?
				OR LOWER(u.second_name) LIKE ?
				OR LOWER(u.first_last_name) LIKE ?
				OR LOWER(u.second_last_name) LIKE ?
				OR LOWER(TRIM(u.first_name || ' ' || u.second_name || ' ' || u.first_last_name || ' ' || u.second_last_name)) LIKE ?
			)
		`)
		args = append(args, q, q, q, q, q, q, q)
	}

	if school != "" {
		conditions = append(conditions, `
			EXISTS (
				SELECT 1
				FROM user_schools us
				JOIN schools s ON s.id = us.school_id
				WHERE us.username = u.username AND LOWER(s.name) LIKE ?
			)
		`)
		args = append(args, "%"+strings.ToLower(school)+"%")
	}

	if role != "" {
		conditions = append(conditions, `u.role = ?`)
		args = append(args, role)
	}

	if grade != "" {
		conditions = append(conditions, `
			EXISTS (
				SELECT 1 FROM user_grades ug
				WHERE ug.username = u.username AND ug.grade = ?
			)
		`)
		args = append(args, grade)
	}

	if email != "" {
		conditions = append(conditions, `LOWER(u.email) = LOWER(?)`)
		args = append(args, email)
	}

	if phone != "" {
		conditions = append(conditions, `u.phone_number = ?`)
		args = append(args, phone)
	}

	if len(conditions) > 0 {
		baseQuery += " WHERE " + strings.Join(conditions, " AND ")
	}

	baseQuery += ` ORDER BY u.first_name, u.first_last_name, u.username `

	rows, err := s.DB.Query(baseQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	defer rows.Close()

	results := make([]*models.User, 0)
	for rows.Next() {
		var u models.User
		if err := rows.Scan(
			&u.Username,
			&u.FirstName,
			&u.SecondName,
			&u.FirstLastName,
			&u.SecondLastName,
			&u.Role,
			&u.PhoneNumber,
			&u.Email,
		); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		u.Classes = []int{}
		results = append(results, &u)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users: %w", err)
	}

	if len(results) == 0 {
		return results, nil
	}

	if err := s.hydrateUsers(results); err != nil {
		return nil, err
	}
	return results, nil
}

func (s *Store) hydrateUsers(users []*models.User) error {
	usernames := make([]string, len(users))
	for i, user := range users {
		usernames[i] = user.Username
	}

	schoolsByUser := make(map[string][]*models.School, len(users))
	gradesByUser := make(map[string][]string, len(users))
	classesByUser := make(map[string][]int, len(users))

	for start := 0; start < len(usernames); start += 500 {
		end := start + 500
		if end > len(usernames) {
			end = len(usernames)
		}

		placeholders := make([]string, end-start)
		args := make([]any, end-start)
		for i, username := range usernames[start:end] {
			placeholders[i] = "?"
			args[i] = username
		}
		inClause := strings.Join(placeholders, ",")

		schoolRows, err := s.DB.Query(`
			SELECT us.username, s.id, s.name
			FROM user_schools us
			JOIN schools s ON s.id = us.school_id
			WHERE us.username IN (`+inClause+`)
			ORDER BY us.username ASC, s.name COLLATE NOCASE ASC
		`, args...)
		if err != nil {
			return fmt.Errorf("load user schools: %w", err)
		}
		for schoolRows.Next() {
			var username string
			var school models.School
			if err := schoolRows.Scan(&username, &school.ID, &school.Name); err != nil {
				schoolRows.Close()
				return fmt.Errorf("scan user school: %w", err)
			}
			schoolsByUser[username] = append(schoolsByUser[username], &school)
		}
		if err := schoolRows.Err(); err != nil {
			schoolRows.Close()
			return fmt.Errorf("iterate user schools: %w", err)
		}
		schoolRows.Close()

		gradeRows, err := s.DB.Query(`
			SELECT username, grade
			FROM user_grades
			WHERE username IN (`+inClause+`)
			ORDER BY username ASC, grade ASC
		`, args...)
		if err != nil {
			return fmt.Errorf("load user grades: %w", err)
		}
		for gradeRows.Next() {
			var username, grade string
			if err := gradeRows.Scan(&username, &grade); err != nil {
				gradeRows.Close()
				return fmt.Errorf("scan user grade: %w", err)
			}
			gradesByUser[username] = append(gradesByUser[username], grade)
		}
		if err := gradeRows.Err(); err != nil {
			gradeRows.Close()
			return fmt.Errorf("iterate user grades: %w", err)
		}
		gradeRows.Close()

		classRows, err := s.DB.Query(`
			SELECT username, class_id
			FROM class_users
			WHERE username IN (`+inClause+`)
			ORDER BY username ASC, class_id ASC
		`, args...)
		if err != nil {
			return fmt.Errorf("load user classes: %w", err)
		}
		for classRows.Next() {
			var username string
			var classID int
			if err := classRows.Scan(&username, &classID); err != nil {
				classRows.Close()
				return fmt.Errorf("scan user class: %w", err)
			}
			classesByUser[username] = append(classesByUser[username], classID)
		}
		if err := classRows.Err(); err != nil {
			classRows.Close()
			return fmt.Errorf("iterate user classes: %w", err)
		}
		classRows.Close()
	}

	for _, user := range users {
		if schools := schoolsByUser[user.Username]; schools != nil {
			user.Schools = schools
		}
		if grades := gradesByUser[user.Username]; grades != nil {
			user.Grades = grades
		}
		if classes := classesByUser[user.Username]; classes != nil {
			user.Classes = classes
		}
	}
	return nil
}

// GetUserDisplayNames resolves a batch of usernames to full names.
func (s *Store) GetUserDisplayNames(usernames []string) (map[string]string, error) {
	names := make(map[string]string, len(usernames))
	if len(usernames) == 0 {
		return names, nil
	}

	for start := 0; start < len(usernames); start += 500 {
		end := start + 500
		if end > len(usernames) {
			end = len(usernames)
		}

		placeholders := make([]string, end-start)
		args := make([]any, end-start)
		for i, username := range usernames[start:end] {
			placeholders[i] = "?"
			args[i] = username
		}

		rows, err := s.DB.Query(`
			SELECT username, first_name, second_name, first_last_name, second_last_name
			FROM users
			WHERE username IN (`+strings.Join(placeholders, ",")+`)
		`, args...)
		if err != nil {
			return nil, fmt.Errorf("load user names: %w", err)
		}

		for rows.Next() {
			var username, firstName, secondName, firstLastName, secondLastName string
			if err := rows.Scan(&username, &firstName, &secondName, &firstLastName, &secondLastName); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan user name: %w", err)
			}
			name := models.JoinFullName(firstName, secondName, firstLastName, secondLastName)
			if name == "" {
				name = username
			}
			names[username] = name
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("iterate user names: %w", err)
		}
		rows.Close()
	}
	return names, nil
}
