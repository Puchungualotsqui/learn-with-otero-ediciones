package sqlite

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"frontend/database/models"
	"slices"
	"strings"
	"time"
)

const activationCodeLength = 12

var (
	ErrActivationBatchNotFound    = errors.New("activation batch not found")
	ErrActivationCodeNotFound     = errors.New("activation code not found")
	ErrActivationCodeInvalid      = errors.New("activation code invalid")
	ErrActivationCodeUsed         = errors.New("activation code already used")
	ErrActivationCodeWrongSubject = errors.New("activation code belongs to another subject")
	ErrActivationCodeWrongGrade   = errors.New("activation code belongs to another grade")
	ErrActivationBatchNameTaken   = errors.New("activation batch name already exists")
	ErrSubjectAlreadyActivated    = errors.New("subject already activated")
)

var activationCodeCleaner = strings.NewReplacer(
	" ", "",
	"-", "",
	"_", "",
	"\n", "",
	"\r", "",
	"\t", "",
)

func normalizeActivationCode(code string) string {
	return activationCodeCleaner.Replace(strings.ToUpper(strings.TrimSpace(code)))
}

func generateActivationCode() (string, error) {
	b := make([]byte, activationCodeLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var code strings.Builder
	code.Grow(activationCodeLength)
	for _, value := range b {
		code.WriteByte(classCodeAlphabet[int(value)%len(classCodeAlphabet)])
	}
	return code.String(), nil
}

func generateUniqueActivationCode(tx *sql.Tx) (string, error) {
	for attempt := 0; attempt < 20; attempt++ {
		code, err := generateActivationCode()
		if err != nil {
			return "", err
		}
		var count int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM activation_codes WHERE code = ?`, code).Scan(&count); err != nil {
			return "", err
		}
		if count == 0 {
			return code, nil
		}
	}
	return "", fmt.Errorf("could not generate a unique activation code")
}

func (s *Store) CreateActivationBatch(name, subject, grade string, count int) (*models.ActivationBatch, error) {
	name = strings.TrimSpace(name)
	subject = strings.TrimSpace(subject)
	grade = strings.TrimSpace(grade)
	if name == "" {
		return nil, fmt.Errorf("batch name is required")
	}
	if subject == "" {
		return nil, fmt.Errorf("subject is required")
	}
	if grade == "" {
		return nil, fmt.Errorf("grade is required")
	}
	if !slices.Contains(Grades, grade) {
		return nil, fmt.Errorf("grade is invalid")
	}
	if count <= 0 || count > 1000 {
		return nil, fmt.Errorf("invalid code count")
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var subjectExists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM subjects WHERE name = ?`, subject).Scan(&subjectExists); err != nil {
		return nil, err
	}
	if subjectExists == 0 {
		return nil, fmt.Errorf("subject not found")
	}

	createdAt := time.Now().UTC().Format(time.RFC3339)
	res, err := tx.Exec(`
		INSERT INTO activation_batches (name, subject, grade, created_at)
		VALUES (?, ?, ?, ?)
	`, name, subject, grade, createdAt)
	if err != nil {
		return nil, err
	}
	batchID, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}

	stmt, err := tx.Prepare(`
		INSERT INTO activation_codes (batch_id, code, state)
		VALUES (?, ?, ?)
	`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	for i := 0; i < count; i++ {
		code, err := generateUniqueActivationCode(tx)
		if err != nil {
			return nil, err
		}
		if _, err := stmt.Exec(batchID, code, models.ActivationStateValid); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &models.ActivationBatch{
		ID:        int(batchID),
		Name:      name,
		Subject:   subject,
		Grade:     grade,
		CreatedAt: createdAt,
		Total:     count,
		Valid:     count,
	}, nil
}

func (s *Store) ListActivationBatches() ([]*models.ActivationBatch, error) {
	rows, err := s.DB.Query(`
		SELECT
			b.id,
			b.name,
			b.subject,
			b.grade,
			b.created_at,
			COUNT(c.id),
			COALESCE(SUM(CASE WHEN c.state = 'valid' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN c.state = 'invalid' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN c.state = 'used' THEN 1 ELSE 0 END), 0)
		FROM activation_batches b
		LEFT JOIN activation_codes c ON c.batch_id = b.id
		GROUP BY b.id
		ORDER BY b.id DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list activation batches: %w", err)
	}
	defer rows.Close()

	batches := make([]*models.ActivationBatch, 0)
	for rows.Next() {
		var batch models.ActivationBatch
		if err := rows.Scan(
			&batch.ID,
			&batch.Name,
			&batch.Subject,
			&batch.Grade,
			&batch.CreatedAt,
			&batch.Total,
			&batch.Valid,
			&batch.Invalid,
			&batch.Used,
		); err != nil {
			return nil, fmt.Errorf("scan activation batch: %w", err)
		}
		batches = append(batches, &batch)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate activation batches: %w", err)
	}
	return batches, nil
}

func (s *Store) GetActivationBatch(batchID int) (*models.ActivationBatch, error) {
	row := s.DB.QueryRow(`
		SELECT
			b.id,
			b.name,
			b.subject,
			b.grade,
			b.created_at,
			COUNT(c.id),
			COALESCE(SUM(CASE WHEN c.state = 'valid' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN c.state = 'invalid' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN c.state = 'used' THEN 1 ELSE 0 END), 0)
		FROM activation_batches b
		LEFT JOIN activation_codes c ON c.batch_id = b.id
		WHERE b.id = ?
		GROUP BY b.id
	`, batchID)

	var batch models.ActivationBatch
	if err := row.Scan(
		&batch.ID,
		&batch.Name,
		&batch.Subject,
		&batch.Grade,
		&batch.CreatedAt,
		&batch.Total,
		&batch.Valid,
		&batch.Invalid,
		&batch.Used,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrActivationBatchNotFound
		}
		return nil, fmt.Errorf("get activation batch: %w", err)
	}
	return &batch, nil
}

func scanActivationCode(scanner interface{ Scan(dest ...any) error }) (*models.ActivationCode, error) {
	var code models.ActivationCode
	var firstName, secondName, firstLastName, secondLastName string
	if err := scanner.Scan(
		&code.ID,
		&code.BatchID,
		&code.Code,
		&code.State,
		&code.Subject,
		&code.UsedBy,
		&code.UsedSchool,
		&code.UsedAt,
		&firstName,
		&secondName,
		&firstLastName,
		&secondLastName,
	); err != nil {
		return nil, err
	}
	if code.UsedBy != "" {
		code.UsedByName = models.JoinFullName(firstName, secondName, firstLastName, secondLastName)
	}
	return &code, nil
}

const activationCodeSelect = `
	SELECT
		c.id,
		c.batch_id,
		c.code,
		c.state,
		b.subject,
		c.used_by,
		c.used_school,
		c.used_at,
		COALESCE(u.first_name, ''),
		COALESCE(u.second_name, ''),
		COALESCE(u.first_last_name, ''),
		COALESCE(u.second_last_name, '')
	FROM activation_codes c
	JOIN activation_batches b ON b.id = c.batch_id
	LEFT JOIN users u ON u.username = c.used_by
`

func (s *Store) ListActivationCodesByBatch(batchID int) ([]*models.ActivationCode, error) {
	rows, err := s.DB.Query(activationCodeSelect+`
		WHERE c.batch_id = ?
		ORDER BY c.id ASC
	`, batchID)
	if err != nil {
		return nil, fmt.Errorf("list activation codes: %w", err)
	}
	defer rows.Close()

	codes := make([]*models.ActivationCode, 0)
	for rows.Next() {
		code, err := scanActivationCode(rows)
		if err != nil {
			return nil, fmt.Errorf("scan activation code: %w", err)
		}
		codes = append(codes, code)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate activation codes: %w", err)
	}
	return codes, nil
}

func (s *Store) GetActivationCode(codeID int) (*models.ActivationCode, error) {
	row := s.DB.QueryRow(activationCodeSelect+`
		WHERE c.id = ?
	`, codeID)
	code, err := scanActivationCode(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrActivationCodeNotFound
		}
		return nil, fmt.Errorf("get activation code: %w", err)
	}
	return code, nil
}

func (s *Store) SetActivationCodeState(codeID int, state string) error {
	if state != models.ActivationStateValid && state != models.ActivationStateInvalid {
		return fmt.Errorf("invalid activation code state")
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var current string
	if err := tx.QueryRow(`SELECT state FROM activation_codes WHERE id = ?`, codeID).Scan(&current); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrActivationCodeNotFound
		}
		return err
	}
	if current == models.ActivationStateUsed {
		return ErrActivationCodeUsed
	}

	if _, err := tx.Exec(`UPDATE activation_codes SET state = ? WHERE id = ?`, state, codeID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ToggleActivationCode(codeID int) (int, error) {
	code, err := s.GetActivationCode(codeID)
	if err != nil {
		return 0, err
	}
	if code.State == models.ActivationStateUsed {
		return code.BatchID, ErrActivationCodeUsed
	}

	target := models.ActivationStateInvalid
	if code.State == models.ActivationStateInvalid {
		target = models.ActivationStateValid
	}
	if code.State != models.ActivationStateValid && code.State != models.ActivationStateInvalid {
		return code.BatchID, fmt.Errorf("invalid activation code state")
	}
	if err := s.SetActivationCodeState(codeID, target); err != nil {
		return code.BatchID, err
	}
	return code.BatchID, nil
}

func (s *Store) InvalidateBatchCodes(batchID int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM activation_batches WHERE id = ?`, batchID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrActivationBatchNotFound
	}

	if _, err := tx.Exec(`
		UPDATE activation_codes
		SET state = ?
		WHERE batch_id = ? AND state = ?
	`, models.ActivationStateInvalid, batchID, models.ActivationStateValid); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ReactivateBatchCodes(batchID int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM activation_batches WHERE id = ?`, batchID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrActivationBatchNotFound
	}

	if _, err := tx.Exec(`
		UPDATE activation_codes
		SET state = ?
		WHERE batch_id = ? AND state = ?
	`, models.ActivationStateValid, batchID, models.ActivationStateInvalid); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) HasStudentSubject(username, subject string) (bool, error) {
	var count int
	if err := s.DB.QueryRow(`
		SELECT COUNT(*)
		FROM student_subjects
		WHERE username = ? AND subject = ?
	`, username, subject).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Store) ListStudentSubjects(username string) (map[string]bool, error) {
	rows, err := s.DB.Query(`
		SELECT subject
		FROM student_subjects
		WHERE username = ?
	`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	subjects := make(map[string]bool)
	for rows.Next() {
		var subject string
		if err := rows.Scan(&subject); err != nil {
			return nil, err
		}
		subjects[subject] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return subjects, nil
}

// ActivateSubject consumes a valid one-time code and records the subject as
// activated for the student. Used codes can never become valid again.
func (s *Store) ActivateSubject(username, rawCode, requiredSubject, usedSchool string, allowedGrades []string) (*models.ActivationCode, error) {
	code := normalizeActivationCode(rawCode)
	if code == "" {
		return nil, ErrActivationCodeNotFound
	}
	requiredSubject = strings.TrimSpace(requiredSubject)

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var codeID, batchID int
	var state, subject, grade string
	if err := tx.QueryRow(`
		SELECT c.id, c.batch_id, c.state, b.subject, b.grade
		FROM activation_codes c
		JOIN activation_batches b ON b.id = c.batch_id
		WHERE c.code = ?
	`, code).Scan(&codeID, &batchID, &state, &subject, &grade); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrActivationCodeNotFound
		}
		return nil, err
	}

	switch state {
	case models.ActivationStateInvalid:
		return nil, ErrActivationCodeInvalid
	case models.ActivationStateUsed:
		return nil, ErrActivationCodeUsed
	case models.ActivationStateValid:
	default:
		return nil, ErrActivationCodeInvalid
	}

	if requiredSubject != "" && subject != requiredSubject {
		return nil, ErrActivationCodeWrongSubject
	}

	if len(allowedGrades) > 0 && grade != "" && !slices.Contains(allowedGrades, grade) {
		return nil, ErrActivationCodeWrongGrade
	}

	var alreadyActivated int
	if err := tx.QueryRow(`
		SELECT COUNT(*)
		FROM student_subjects
		WHERE username = ? AND subject = ?
	`, username, subject).Scan(&alreadyActivated); err != nil {
		return nil, err
	}
	if alreadyActivated > 0 {
		return nil, ErrSubjectAlreadyActivated
	}

	usedAt := time.Now().UTC().Format(time.RFC3339)
	res, err := tx.Exec(`
		UPDATE activation_codes
		SET state = ?, used_by = ?, used_school = ?, used_at = ?
		WHERE id = ? AND state = ?
	`, models.ActivationStateUsed, username, usedSchool, usedAt, codeID, models.ActivationStateValid)
	if err != nil {
		return nil, err
	}
	if rows, err := res.RowsAffected(); err == nil && rows == 0 {
		return nil, ErrActivationCodeUsed
	}

	if _, err := tx.Exec(`
		INSERT INTO student_subjects (username, subject, code_id, activated_at)
		VALUES (?, ?, ?, ?)
	`, username, subject, codeID, usedAt); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &models.ActivationCode{
		ID:         codeID,
		BatchID:    batchID,
		Code:       code,
		State:      models.ActivationStateUsed,
		Subject:    subject,
		UsedBy:     username,
		UsedSchool: usedSchool,
		UsedAt:     usedAt,
	}, nil
}

// RenameActivationBatch changes the display name of a batch, rejecting
// duplicates (case-insensitive) among all batches.
func (s *Store) RenameActivationBatch(batchID int, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("batch name is required")
	}
	if len([]rune(name)) > 100 {
		return fmt.Errorf("batch name is too long")
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM activation_batches WHERE id = ?`, batchID).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrActivationBatchNotFound
	}

	var duplicate int
	if err := tx.QueryRow(`
		SELECT COUNT(*)
		FROM activation_batches
		WHERE id <> ? AND LOWER(name) = LOWER(?)
	`, batchID, name).Scan(&duplicate); err != nil {
		return err
	}
	if duplicate > 0 {
		return ErrActivationBatchNameTaken
	}

	if _, err := tx.Exec(`UPDATE activation_batches SET name = ? WHERE id = ?`, name, batchID); err != nil {
		return err
	}
	return tx.Commit()
}
