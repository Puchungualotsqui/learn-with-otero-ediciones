package sqlite

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"frontend/database/models"
	"strings"
)

var Grades []string = []string{
	"1primaria", "2primaria", "3primaria", "4primaria", "5primaria", "6primaria",
	"1secundaria", "2secundaria", "3secundaria", "4secundaria", "5secundaria", "6secundaria",
}

const classCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
const classCodeLength = 8

var ErrClassNotFound = errors.New("class not found")

type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

type classScanner interface {
	Scan(dest ...any) error
}

func scanClass(scanner classScanner, c *models.Class) error {
	return scanner.Scan(
		&c.Id,
		&c.Name,
		&c.StudentName,
		&c.Description,
		&c.Grade,
		&c.Subject,
		&c.SchoolID,
		&c.Paralelo,
		&c.Code,
	)
}

func generateClassCode() (string, error) {
	b := make([]byte, classCodeLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var code strings.Builder
	code.Grow(classCodeLength)
	for _, value := range b {
		code.WriteByte(classCodeAlphabet[int(value)%len(classCodeAlphabet)])
	}
	return code.String(), nil
}

func generateUniqueClassCode(q rowQuerier) (string, error) {
	for attempt := 0; attempt < 20; attempt++ {
		code, err := generateClassCode()
		if err != nil {
			return "", err
		}
		var count int
		if err := q.QueryRow(`SELECT COUNT(*) FROM classes WHERE code = ?`, code).Scan(&count); err != nil {
			return "", err
		}
		if count == 0 {
			return code, nil
		}
	}
	return "", fmt.Errorf("could not generate a unique class code")
}

func (s *Store) CreateClass(name, description, grade, subject string) (*models.Class, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	code, err := generateUniqueClassCode(tx)
	if err != nil {
		return nil, err
	}

	res, err := tx.Exec(`
		INSERT INTO classes (
			name, student_name, description, grade, subject, school_id, paralelo, code
		)
		VALUES (?, ?, ?, ?, ?, 0, '', ?)
	`, name, name, description, grade, subject, code)
	if err != nil {
		return nil, err
	}

	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	class := &models.Class{
		Id:          int(id),
		Name:        name,
		StudentName: name,
		Description: description,
		Grade:       grade,
		Subject:     subject,
		Code:        code,
		Users:       []string{}, // empty by default
	}

	return class, nil
}

// CreateClassForProfessor creates a class with a generated name and code, and
// enrolls its creator as the professor of record.
func (s *Store) CreateClassForProfessor(creator string, schoolID int, subject, grade, paralelo string) (*models.Class, error) {
	subject = strings.TrimSpace(subject)
	grade = strings.TrimSpace(grade)
	paralelo = strings.Join(strings.Fields(paralelo), " ")
	if subject == "" || grade == "" {
		return nil, fmt.Errorf("subject and grade are required")
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var schoolName string
	if err := tx.QueryRow(`SELECT name FROM schools WHERE id = ?`, schoolID).Scan(&schoolName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("school not found")
		}
		return nil, err
	}

	fullBase := schoolName + " - " + subject
	studentBase := subject
	if paralelo != "" {
		fullBase += " - " + paralelo
		studentBase += " - " + paralelo
	}

	var name, studentName string
	for n := 1; ; n++ {
		candidate := fmt.Sprintf("%s - %d", fullBase, n)
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM classes WHERE name = ?`, candidate).Scan(&count); err != nil {
			return nil, err
		}
		if count == 0 {
			name = candidate
			studentName = fmt.Sprintf("%s - %d", studentBase, n)
			break
		}
	}

	code, err := generateUniqueClassCode(tx)
	if err != nil {
		return nil, err
	}

	res, err := tx.Exec(`
		INSERT INTO classes (
			name, student_name, description, grade, subject, school_id, paralelo, code
		)
		VALUES (?, ?, '', ?, ?, ?, ?, ?)
	`, name, studentName, grade, subject, schoolID, paralelo, code)
	if err != nil {
		return nil, err
	}

	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO class_users (class_id, username)
		VALUES (?, ?)
	`, id, creator); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &models.Class{
		Id:          int(id),
		Name:        name,
		StudentName: studentName,
		Description: "",
		Grade:       grade,
		Subject:     subject,
		SchoolID:    schoolID,
		Paralelo:    paralelo,
		Code:        code,
		Users:       []string{creator},
	}, nil
}

func (s *Store) GetClass(id int) (*models.Class, error) {
	row := s.DB.QueryRow(`
		SELECT id, name, student_name, description, grade, subject, school_id, paralelo, code
		FROM classes
		WHERE id = ?
	`, id)

	var c models.Class
	if err := scanClass(row, &c); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrClassNotFound
		}
		return nil, err
	}

	userRows, err := s.DB.Query(`
		SELECT username
		FROM class_users
		WHERE class_id = ?
		ORDER BY username
	`, id)
	if err != nil {
		return nil, err
	}
	defer userRows.Close()

	for userRows.Next() {
		var username string
		if err := userRows.Scan(&username); err != nil {
			return nil, err
		}
		c.Users = append(c.Users, username)
	}

	return &c, userRows.Err()
}

func (s *Store) GetClassByCode(code string) (*models.Class, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return nil, ErrClassNotFound
	}
	row := s.DB.QueryRow(`
		SELECT id, name, student_name, description, grade, subject, school_id, paralelo, code
		FROM classes
		WHERE UPPER(code) = ?
	`, code)

	var c models.Class
	if err := scanClass(row, &c); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrClassNotFound
		}
		return nil, err
	}
	return &c, nil
}

func (s *Store) ClassHasUser(classID int, username string) (bool, error) {
	var count int
	if err := s.DB.QueryRow(`
		SELECT COUNT(*)
		FROM class_users
		WHERE class_id = ? AND username = ?
	`, classID, username).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Store) RefreshClassCode(classID int) (string, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM classes WHERE id = ?`, classID).Scan(&exists); err != nil {
		return "", err
	}
	if exists == 0 {
		return "", ErrClassNotFound
	}

	code, err := generateUniqueClassCode(tx)
	if err != nil {
		return "", err
	}

	if _, err := tx.Exec(`UPDATE classes SET code = ? WHERE id = ?`, code, classID); err != nil {
		return "", err
	}

	if err := tx.Commit(); err != nil {
		return "", err
	}
	return code, nil
}

func (s *Store) AddUserToClass(classID int, username string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO class_users (class_id, username)
		VALUES (?, ?)
	`, classID, username); err != nil {
		return err
	}

	// A student who joins later still needs a submission row for every
	// assignment that already exists in the class.
	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO submissions (
			class_id, assignment_id, username, description, submitted_at, grade
		)
		SELECT a.class_id, a.id, ?, '', '', ''
		FROM assignments a
		JOIN users u ON u.username = ? AND u.role = 'student'
		WHERE a.class_id = ?
	`, username, username, classID); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Store) RemoveUserFromClass(classID int, username string) error {
	_, err := s.DB.Exec(`
		DELETE FROM class_users
		WHERE class_id = ? AND username = ?
	`, classID, username)
	return err
}

func (s *Store) DeleteClass(classID int) error {
	_, err := s.DB.Exec(`DELETE FROM classes WHERE id = ?`, classID)
	return err
}

func (s *Store) UpdateClass(id int, name, description, grade, subject string) error {
	_, err := s.DB.Exec(`
		UPDATE classes
		SET name = ?, description = ?, grade = ?, subject = ?,
			student_name = CASE WHEN school_id = 0 THEN ? ELSE student_name END
		WHERE id = ?
	`, name, description, grade, subject, name, id)
	return err
}

func (s *Store) SearchClasses(idQuery, nameQuery, descQuery, grade, subject string) ([]*models.Class, error) {
	query := `
		SELECT id, name, student_name, description, grade, subject, school_id, paralelo, code
		FROM classes
		WHERE 1=1
	`
	args := make([]any, 0)

	if idQuery != "" {
		query += ` AND CAST(id AS TEXT) LIKE ?`
		args = append(args, "%"+idQuery+"%")
	}

	if nameQuery != "" {
		query += ` AND LOWER(name) LIKE ?`
		args = append(args, "%"+strings.ToLower(nameQuery)+"%")
	}

	if descQuery != "" {
		query += ` AND LOWER(description) LIKE ?`
		args = append(args, "%"+strings.ToLower(descQuery)+"%")
	}

	if grade != "" {
		query += ` AND grade = ?`
		args = append(args, grade)
	}

	if subject != "" {
		query += ` AND LOWER(subject) LIKE ?`
		args = append(args, "%"+strings.ToLower(subject)+"%")
	}

	query += ` ORDER BY id DESC`

	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("query classes: %w", err)
	}
	defer rows.Close()

	results := make([]*models.Class, 0)
	for rows.Next() {
		var c models.Class
		if err := scanClass(rows, &c); err != nil {
			return nil, fmt.Errorf("scan class: %w", err)
		}

		results = append(results, &c)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate classes: %w", err)
	}

	return results, nil
}

func (s *Store) GetClassesByIDs(classIDs []int) (map[int]*models.Class, error) {
	classes := make(map[int]*models.Class, len(classIDs))
	if len(classIDs) == 0 {
		return classes, nil
	}

	placeholders := make([]string, len(classIDs))
	args := make([]any, len(classIDs))
	for i, classID := range classIDs {
		placeholders[i] = "?"
		args[i] = classID
	}

	rows, err := s.DB.Query(`
		SELECT id, name, student_name, description, grade, subject, school_id, paralelo, code
		FROM classes
		WHERE id IN (`+strings.Join(placeholders, ",")+`)
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query classes by ids: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var class models.Class
		if err := scanClass(rows, &class); err != nil {
			return nil, fmt.Errorf("scan class by id: %w", err)
		}
		classes[class.Id] = &class
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate classes by ids: %w", err)
	}
	return classes, nil
}

// EnsureSubjectFallbackClass creates (or reuses) a resources-only fallback class
// for a student who activated a subject without an enrolled class. The class is
// named "<subject>: <grade>" and is automatically shared/enrolled for students.
func (s *Store) EnsureSubjectFallbackClass(username, subject, grade string) (*models.Class, error) {
	subject = strings.TrimSpace(subject)
	grade = strings.TrimSpace(grade)
	if subject == "" || grade == "" {
		return nil, fmt.Errorf("subject and grade are required")
	}

	// Reuse an existing fallback class for this subject/grade.
	row := s.DB.QueryRow(`
		SELECT id, name, student_name, description, grade, subject, school_id, paralelo, code
		FROM classes
		WHERE subject = ? AND grade = ? AND school_id = 0
		LIMIT 1
	`, subject, grade)
	var c models.Class
	if err := scanClass(row, &c); err == nil {
		if err := s.AddUserToClass(c.Id, username); err != nil {
			return nil, err
		}
		return s.GetClass(c.Id)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	name := fmt.Sprintf("%s: %s", subject, models.GradeLabel(grade))
	code, err := generateUniqueClassCode(tx)
	if err != nil {
		return nil, err
	}

	res, err := tx.Exec(`
		INSERT INTO classes (
			name, student_name, description, grade, subject, school_id, paralelo, code
		)
		VALUES (?, ?, '', ?, ?, 0, '', ?)
	`, name, name, grade, subject, code)
	if err != nil {
		return nil, err
	}

	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO class_users (class_id, username)
		VALUES (?, ?)
	`, id, username); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &models.Class{
		Id:          int(id),
		Name:        name,
		StudentName: name,
		Description: "",
		Grade:       grade,
		Subject:     subject,
		Code:        code,
		Users:       []string{username},
	}, nil
}

func (s *Store) GetClassesByUsername(username string) ([]*models.Class, error) {
	rows, err := s.DB.Query(`
		SELECT
			c.id,
			c.name,
			c.student_name,
			c.description,
			c.grade,
			c.subject,
			c.school_id,
			c.paralelo,
			c.code
		FROM class_users cu
		JOIN classes c ON c.id = cu.class_id
		WHERE cu.username = ?
		ORDER BY c.id ASC
	`, username)
	if err != nil {
		return nil, fmt.Errorf("query classes by username: %w", err)
	}
	defer rows.Close()

	classes := make([]*models.Class, 0)
	for rows.Next() {
		var c models.Class
		if err := scanClass(rows, &c); err != nil {
			return nil, fmt.Errorf("scan class: %w", err)
		}
		classes = append(classes, &c)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate classes by username: %w", err)
	}

	return classes, nil
}
