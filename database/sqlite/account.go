package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Account change purposes. Each purpose keeps its own pending verification code
// so a code issued for one change cannot authorize another.
const (
	AccountPurposeName     = "name"
	AccountPurposePassword = "password"
	AccountPurposeSchool   = "school"
	AccountPurposeGrade    = "grade"
)

// SetAccountCode stores the hashed verification code for a pending change.
func (s *Store) SetAccountCode(username, purpose, codeHash string, expires time.Time) error {
	if _, err := s.DB.Exec(`
		INSERT INTO account_codes (username, purpose, code_hash, expires_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(username, purpose) DO UPDATE SET
			code_hash = excluded.code_hash,
			expires_at = excluded.expires_at
	`, username, purpose, codeHash, formatTime(expires)); err != nil {
		return fmt.Errorf("set account code: %w", err)
	}
	return nil
}

// GetAccountCode returns the pending code hash and expiry, or empty strings when
// there is no pending code for that purpose.
func (s *Store) GetAccountCode(username, purpose string) (codeHash, expiresAt string, err error) {
	err = s.DB.QueryRow(`
		SELECT code_hash, expires_at
		FROM account_codes
		WHERE username = ? AND purpose = ?
	`, username, purpose).Scan(&codeHash, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("get account code: %w", err)
	}
	return codeHash, expiresAt, nil
}

func (s *Store) ClearAccountCode(username, purpose string) error {
	if _, err := s.DB.Exec(`
		DELETE FROM account_codes WHERE username = ? AND purpose = ?
	`, username, purpose); err != nil {
		return fmt.Errorf("clear account code: %w", err)
	}
	return nil
}

// UpdateUserNames updates the editable name parts. As on registration, the first
// name and first last name are required.
func (s *Store) UpdateUserNames(username, firstName, secondName, firstLastName, secondLastName string) error {
	firstName = strings.TrimSpace(firstName)
	secondName = strings.TrimSpace(secondName)
	firstLastName = strings.TrimSpace(firstLastName)
	secondLastName = strings.TrimSpace(secondLastName)

	if firstName == "" || firstLastName == "" {
		return fmt.Errorf("%w: first name and first last name are required", ErrProfileInvalid)
	}

	res, err := s.DB.Exec(`
		UPDATE users
		SET first_name = ?, second_name = ?, first_last_name = ?, second_last_name = ?
		WHERE username = ?
	`, firstName, secondName, firstLastName, secondLastName, username)
	if err != nil {
		return fmt.Errorf("update user names: %w", err)
	}
	if rows, err := res.RowsAffected(); err == nil && rows == 0 {
		return fmt.Errorf("user not found")
	}
	return nil
}

// UpdateUserSchools replaces the schools of a student or professor, keeping the
// existing schools/grades constraints valid.
func (s *Store) UpdateUserSchools(username string, schoolIDs []int) error {
	role, err := s.userRole(username)
	if err != nil {
		return err
	}
	if role != "student" && role != "professor" {
		return fmt.Errorf("%w: only students and professors have schools", ErrProfileInvalid)
	}

	grades, err := s.GetUserGrades(username)
	if err != nil {
		return err
	}
	schoolIDs = normalizeSchoolIDs(schoolIDs)
	if err := validateUserProfile(role, schoolIDs, grades); err != nil {
		return err
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := replaceUserSchoolsTx(tx, username, schoolIDs); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateUserGrades replaces the grades of a student or professor, keeping the
// existing schools/grades constraints valid.
func (s *Store) UpdateUserGrades(username string, grades []string) error {
	role, err := s.userRole(username)
	if err != nil {
		return err
	}
	if role != "student" && role != "professor" {
		return fmt.Errorf("%w: only students and professors have grades", ErrProfileInvalid)
	}

	schools, err := s.GetUserSchools(username)
	if err != nil {
		return err
	}
	schoolIDs := make([]int, 0, len(schools))
	for _, school := range schools {
		if school != nil {
			schoolIDs = append(schoolIDs, school.ID)
		}
	}

	grades = normalizeGrades(grades)
	if err := validateUserProfile(role, schoolIDs, grades); err != nil {
		return err
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := replaceUserGradesTx(tx, username, grades); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdatePassword replaces the password hash and revokes every session except the
// one making the request, so other devices are signed out.
func (s *Store) UpdatePassword(username, plainPassword, keepSessionID string) error {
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
		SET password_hashed = ?, password_not_hashed = ''
		WHERE username = ?
	`, passwordHash, username)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	if rows, err := res.RowsAffected(); err == nil && rows == 0 {
		return fmt.Errorf("user not found")
	}

	if keepSessionID != "" {
		if _, err := tx.Exec(`
			DELETE FROM sessions WHERE username = ? AND session_id <> ?
		`, username, keepSessionID); err != nil {
			return fmt.Errorf("revoke other sessions: %w", err)
		}
	} else if _, err := tx.Exec(`DELETE FROM sessions WHERE username = ?`, username); err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}

	return tx.Commit()
}

func (s *Store) userRole(username string) (string, error) {
	var role string
	err := s.DB.QueryRow(`SELECT role FROM users WHERE username = ?`, username).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("user not found")
	}
	if err != nil {
		return "", fmt.Errorf("get user role: %w", err)
	}
	return role, nil
}
