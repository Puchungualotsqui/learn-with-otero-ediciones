package sqlite

import (
	"fmt"
	"frontend/database/models"
	"strings"
)

// InitialSchools seeds a new database so registration has at least one option.
var InitialSchools = []string{"Otero Ediciones"}

type SchoolRename struct {
	ID   int
	Name string
}

func (s *Store) CreateInitialSchools() error {
	return s.CreateSchools(InitialSchools)
}

func (s *Store) ListSchools() ([]*models.School, error) {
	rows, err := s.DB.Query(`
		SELECT id, name
		FROM schools
		ORDER BY name COLLATE NOCASE ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list schools: %w", err)
	}
	defer rows.Close()

	schools := make([]*models.School, 0)
	for rows.Next() {
		var school models.School
		if err := rows.Scan(&school.ID, &school.Name); err != nil {
			return nil, fmt.Errorf("scan school: %w", err)
		}
		schools = append(schools, &school)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schools: %w", err)
	}
	return schools, nil
}

func (s *Store) CreateSchools(names []string) error {
	if len(names) == 0 {
		return nil
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT OR IGNORE INTO schools (name) VALUES (?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, err := stmt.Exec(name); err != nil {
			return fmt.Errorf("create school %q: %w", name, err)
		}
	}
	return tx.Commit()
}

// UpdateSchools applies additions, renames and deletions atomically.
func (s *Store) UpdateSchools(add []string, renames []SchoolRename, deleteIDs []int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, id := range deleteIDs {
		var inUse, classesInUse int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM user_schools WHERE school_id = ?`, id).Scan(&inUse); err != nil {
			return fmt.Errorf("check school %d usage: %w", id, err)
		}
		if err := tx.QueryRow(`SELECT COUNT(*) FROM classes WHERE school_id = ?`, id).Scan(&classesInUse); err != nil {
			return fmt.Errorf("check school %d class usage: %w", id, err)
		}
		if inUse > 0 || classesInUse > 0 {
			return fmt.Errorf("no se puede eliminar el colegio %d porque tiene %d usuario(s) y %d clase(s) asignado(s)", id, inUse, classesInUse)
		}
		if _, err := tx.Exec(`DELETE FROM schools WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete school %d: %w", id, err)
		}
	}

	for _, rename := range renames {
		name := strings.TrimSpace(rename.Name)
		if rename.ID <= 0 || name == "" {
			continue
		}
		var duplicate int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM schools WHERE LOWER(name) = LOWER(?) AND id <> ?`, name, rename.ID).Scan(&duplicate); err != nil {
			return fmt.Errorf("check school name %q: %w", name, err)
		}
		if duplicate > 0 {
			return fmt.Errorf("ya existe un colegio llamado %q", name)
		}
		if _, err := tx.Exec(`UPDATE schools SET name = ? WHERE id = ?`, name, rename.ID); err != nil {
			return fmt.Errorf("rename school %d: %w", rename.ID, err)
		}
	}

	for _, name := range add {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		var duplicate int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM schools WHERE LOWER(name) = LOWER(?)`, name).Scan(&duplicate); err != nil {
			return fmt.Errorf("check school name %q: %w", name, err)
		}
		if duplicate > 0 {
			return fmt.Errorf("ya existe un colegio llamado %q", name)
		}
		if _, err := tx.Exec(`INSERT INTO schools (name) VALUES (?)`, name); err != nil {
			return fmt.Errorf("create school %q: %w", name, err)
		}
	}

	return tx.Commit()
}

func (s *Store) GetUserSchools(username string) ([]*models.School, error) {
	rows, err := s.DB.Query(`
		SELECT s.id, s.name
		FROM user_schools us
		JOIN schools s ON s.id = us.school_id
		WHERE us.username = ?
		ORDER BY s.name COLLATE NOCASE ASC
	`, username)
	if err != nil {
		return nil, fmt.Errorf("list user schools: %w", err)
	}
	defer rows.Close()

	schools := make([]*models.School, 0)
	for rows.Next() {
		var school models.School
		if err := rows.Scan(&school.ID, &school.Name); err != nil {
			return nil, fmt.Errorf("scan user school: %w", err)
		}
		schools = append(schools, &school)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user schools: %w", err)
	}
	return schools, nil
}

func (s *Store) GetUserGrades(username string) ([]string, error) {
	rows, err := s.DB.Query(`
		SELECT grade
		FROM user_grades
		WHERE username = ?
		ORDER BY grade ASC
	`, username)
	if err != nil {
		return nil, fmt.Errorf("list user grades: %w", err)
	}
	defer rows.Close()

	grades := make([]string, 0)
	for rows.Next() {
		var grade string
		if err := rows.Scan(&grade); err != nil {
			return nil, fmt.Errorf("scan user grade: %w", err)
		}
		grades = append(grades, grade)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user grades: %w", err)
	}
	return grades, nil
}
