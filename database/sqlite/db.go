package sqlite

import (
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	DB *sql.DB
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}

	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}

	pragmas := []string{
		`PRAGMA foreign_keys = ON;`,
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA busy_timeout = 5000;`,
		`PRAGMA synchronous = NORMAL;`,
	}

	for _, q := range pragmas {
		if _, err := db.Exec(q); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("pragma failed %q: %w", q, err)
		}
	}

	return &Store{DB: db}, nil
}

func (s *Store) Close() error {
	if s == nil || s.DB == nil {
		return nil
	}
	return s.DB.Close()
}

func Init(path string, seedDemo bool) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}

	newDB := false
	if _, err := os.Stat(path); os.IsNotExist(err) {
		newDB = true
	}

	store, err := Open(path)
	if err != nil {
		return nil, err
	}

	if err := store.Migrate(); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}

	if newDB {
		adminPassword := os.Getenv("ADMIN_PASSWORD")
		if adminPassword == "" {
			_ = store.Close()
			return nil, fmt.Errorf("missing ADMIN_PASSWORD env var")
		}

		if _, err := store.CreateUser(NewUser{
			Username:       "admin",
			PlainPassword:  adminPassword,
			FirstName:      "Administrador",
			FirstLastName:  "Otero",
			SecondLastName: "Ediciones",
			Role:           "admin",
			PhoneNumber:    "70832284",
			Email:          "otero_ediciones@gmail.com",
		}); err != nil {
			_ = store.Close()
			return nil, fmt.Errorf("create admin user: %w", err)
		}

		if err := store.CreateInitialSubjects(); err != nil {
			_ = store.Close()
			return nil, fmt.Errorf("create initial subjects: %w", err)
		}

		if err := store.CreateInitialSchools(); err != nil {
			_ = store.Close()
			return nil, fmt.Errorf("create initial schools: %w", err)
		}

		if seedDemo {
			slog.Info("database.seeding_demo")

			schools, err := store.ListSchools()
			if err != nil || len(schools) == 0 {
				_ = store.Close()
				return nil, fmt.Errorf("load seed school: %w", err)
			}
			schoolID := schools[0].ID

			if _, err := store.CreateUser(NewUser{
				Username:      "prof1",
				PlainPassword: "password",
				FirstName:     "Alice",
				FirstLastName: "Smith",
				Role:          "professor",
				PhoneNumber:   "0000000",
				Email:         "prof1@example.com",
				SchoolIDs:     []int{schoolID},
				Grades:        []string{"1primaria"},
			}); err != nil {
				_ = store.Close()
				return nil, fmt.Errorf("create professor user: %w", err)
			}

			if _, err := store.CreateUser(NewUser{
				Username:      "student1",
				PlainPassword: "password",
				FirstName:     "Bob",
				FirstLastName: "Perez",
				Role:          "student",
				PhoneNumber:   "00000",
				Email:         "student1@example.com",
				SchoolIDs:     []int{schoolID},
				Grades:        []string{"1primaria"},
			}); err != nil {
				_ = store.Close()
				return nil, fmt.Errorf("create student user: %w", err)
			}

			class, err := store.CreateClass(
				"Literatura",
				"Clase con el profe Hugo",
				"1primaria",
				"literatura",
			)
			if err != nil {
				_ = store.Close()
				return nil, fmt.Errorf("create sample class: %w", err)
			}

			if err := store.AddUserToClass(class.Id, "prof1"); err != nil {
				_ = store.Close()
				return nil, fmt.Errorf("add professor to class: %w", err)
			}

			if err := store.AddUserToClass(class.Id, "student1"); err != nil {
				_ = store.Close()
				return nil, fmt.Errorf("add student to class: %w", err)
			}

			if _, err := store.DB.Exec(`
				INSERT OR IGNORE INTO student_subjects (username, subject, code_id, activated_at)
				VALUES (?, ?, 0, ?)
			`, "student1", "literatura", time.Now().UTC().Format(time.RFC3339)); err != nil {
				_ = store.Close()
				return nil, fmt.Errorf("activate sample student subject: %w", err)
			}

			if _, err := store.CreateAssignment(
				class.Id,
				"Álgebra I",
				"Resolver los ejercicios de la página 42",
				time.Now().AddDate(0, 0, 7).Format("02/01/2006"),
			); err != nil {
				_ = store.Close()
				return nil, fmt.Errorf("create sample assignment: %w", err)
			}
		}
	}

	if err := store.BackfillMissingSubmissions(); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("backfill submissions: %w", err)
	}

	slog.Info("database.ready", "path", path)
	return store, nil
}

func (s *Store) CreateInitialSubjects() error {
	return s.CreateSubjects(SubjectsNames)
}

func (s *Store) Migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS users (
			username TEXT PRIMARY KEY,
			password_hashed TEXT NOT NULL,
			password_not_hashed TEXT NOT NULL DEFAULT '',
			first_name TEXT NOT NULL DEFAULT '',
			second_name TEXT NOT NULL DEFAULT '',
			first_last_name TEXT NOT NULL DEFAULT '',
			second_last_name TEXT NOT NULL DEFAULT '',
			role TEXT NOT NULL,
			phone_number TEXT NOT NULL DEFAULT '',
			email TEXT NOT NULL DEFAULT '',
			email_verified INTEGER NOT NULL DEFAULT 1,
			verification_code_hash TEXT NOT NULL DEFAULT '',
			verification_expires_at TEXT NOT NULL DEFAULT '',
			reset_code_hash TEXT NOT NULL DEFAULT '',
			reset_expires_at TEXT NOT NULL DEFAULT ''
		);`,

		`CREATE TABLE IF NOT EXISTS subjects (
			name TEXT PRIMARY KEY
		);`,

		`CREATE TABLE IF NOT EXISTS schools (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE COLLATE NOCASE
		);`,

		`CREATE TABLE IF NOT EXISTS user_schools (
			username TEXT NOT NULL,
			school_id INTEGER NOT NULL,
			PRIMARY KEY (username, school_id),
			FOREIGN KEY (username) REFERENCES users(username) ON DELETE CASCADE,
			FOREIGN KEY (school_id) REFERENCES schools(id) ON DELETE CASCADE
		);`,

		`CREATE TABLE IF NOT EXISTS user_grades (
			username TEXT NOT NULL,
			grade TEXT NOT NULL,
			PRIMARY KEY (username, grade),
			FOREIGN KEY (username) REFERENCES users(username) ON DELETE CASCADE
		);`,

		`CREATE TABLE IF NOT EXISTS account_codes (
			username TEXT NOT NULL,
			purpose TEXT NOT NULL,
			code_hash TEXT NOT NULL DEFAULT '',
			expires_at TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (username, purpose),
			FOREIGN KEY (username) REFERENCES users(username) ON DELETE CASCADE
		);`,

		`CREATE TABLE IF NOT EXISTS classes (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			student_name TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			grade TEXT NOT NULL,
			subject TEXT NOT NULL,
			school_id INTEGER NOT NULL DEFAULT 0,
			paralelo TEXT NOT NULL DEFAULT '',
			code TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (subject) REFERENCES subjects(name)
		);`,

		`CREATE TABLE IF NOT EXISTS activation_batches (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			subject TEXT NOT NULL,
			grade TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (subject) REFERENCES subjects(name)
		);`,

		`CREATE TABLE IF NOT EXISTS activation_codes (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			batch_id INTEGER NOT NULL,
			code TEXT NOT NULL UNIQUE,
			state TEXT NOT NULL DEFAULT 'valid',
			used_by TEXT NOT NULL DEFAULT '',
			used_school TEXT NOT NULL DEFAULT '',
			used_at TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (batch_id) REFERENCES activation_batches(id) ON DELETE CASCADE
		);`,

		`CREATE TABLE IF NOT EXISTS student_subjects (
			username TEXT NOT NULL,
			subject TEXT NOT NULL,
			code_id INTEGER NOT NULL DEFAULT 0,
			activated_at TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (username, subject),
			FOREIGN KEY (username) REFERENCES users(username) ON DELETE CASCADE,
			FOREIGN KEY (subject) REFERENCES subjects(name)
		);`,

		`CREATE TABLE IF NOT EXISTS class_users (
			class_id INTEGER NOT NULL,
			username TEXT NOT NULL,
			PRIMARY KEY (class_id, username),
			FOREIGN KEY (class_id) REFERENCES classes(id) ON DELETE CASCADE,
			FOREIGN KEY (username) REFERENCES users(username) ON DELETE CASCADE
		);`,

		`CREATE TABLE IF NOT EXISTS assignments (
			id INTEGER PRIMARY KEY,
			class_id INTEGER NOT NULL,
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			due_date TEXT NOT NULL,
			FOREIGN KEY (class_id) REFERENCES classes(id) ON DELETE CASCADE
		);`,

		`CREATE TABLE IF NOT EXISTS assignment_content (
			assignment_id INTEGER NOT NULL,
			idx INTEGER NOT NULL,
			value TEXT NOT NULL,
			PRIMARY KEY (assignment_id, idx),
			FOREIGN KEY (assignment_id) REFERENCES assignments(id) ON DELETE CASCADE
		);`,

		`CREATE TABLE IF NOT EXISTS submissions (
			class_id INTEGER NOT NULL,
			assignment_id INTEGER NOT NULL,
			username TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			submitted_at TEXT NOT NULL DEFAULT '',
			grade TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (class_id, assignment_id, username),
			FOREIGN KEY (class_id) REFERENCES classes(id) ON DELETE CASCADE,
			FOREIGN KEY (assignment_id) REFERENCES assignments(id) ON DELETE CASCADE,
			FOREIGN KEY (username) REFERENCES users(username) ON DELETE CASCADE
		);`,

		`CREATE TABLE IF NOT EXISTS submission_content (
			class_id INTEGER NOT NULL,
			assignment_id INTEGER NOT NULL,
			username TEXT NOT NULL,
			idx INTEGER NOT NULL,
			value TEXT NOT NULL,
			PRIMARY KEY (class_id, assignment_id, username, idx),
			FOREIGN KEY (class_id, assignment_id, username)
				REFERENCES submissions(class_id, assignment_id, username)
				ON DELETE CASCADE
		);`,

		`CREATE TABLE IF NOT EXISTS assets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			subject TEXT NOT NULL,
			grade TEXT NOT NULL,
			name TEXT NOT NULL,
			original_name TEXT NOT NULL,
			url TEXT NOT NULL,
			student_visibility INTEGER NOT NULL DEFAULT 0,
			professor_visibility INTEGER NOT NULL DEFAULT 0,
			hidden INTEGER NOT NULL DEFAULT 0,
			UNIQUE(subject, grade, name)
		);`,

		`CREATE TABLE IF NOT EXISTS sessions (
			session_id TEXT PRIMARY KEY,
			username TEXT NOT NULL,
			created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (username) REFERENCES users(username) ON DELETE CASCADE
		);`,

		`CREATE INDEX IF NOT EXISTS idx_classes_subject_grade
			ON classes(subject, grade);`,

		`CREATE INDEX IF NOT EXISTS idx_activation_batches_subject
			ON activation_batches(subject);`,

		`CREATE INDEX IF NOT EXISTS idx_activation_codes_batch
			ON activation_codes(batch_id);`,

		`CREATE INDEX IF NOT EXISTS idx_activation_codes_state
			ON activation_codes(state);`,

		`CREATE INDEX IF NOT EXISTS idx_assignments_class_id
			ON assignments(class_id);`,

		`CREATE INDEX IF NOT EXISTS idx_class_users_username
			ON class_users(username);`,

		`CREATE INDEX IF NOT EXISTS idx_submissions_assignment
			ON submissions(class_id, assignment_id);`,

		`CREATE INDEX IF NOT EXISTS idx_assets_subject_grade
			ON assets(subject, grade);`,

		`CREATE INDEX IF NOT EXISTS idx_sessions_username
			ON sessions(username);`,

		`CREATE INDEX IF NOT EXISTS idx_sessions_created_at
			ON sessions(created_at);`,

		`CREATE INDEX IF NOT EXISTS idx_user_schools_school_id
			ON user_schools(school_id);`,

		`CREATE INDEX IF NOT EXISTS idx_user_grades_grade
			ON user_grades(grade);`,
	}

	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("migration failed: %w", err)
		}
	}

	if err := s.ensureAssetHiddenColumn(); err != nil {
		return err
	}

	if _, err := s.DB.Exec(`CREATE INDEX IF NOT EXISTS idx_assets_visible ON assets(subject, grade, hidden)`); err != nil {
		return fmt.Errorf("create visible assets index: %w", err)
	}

	if err := s.ensureClassColumns(); err != nil {
		return err
	}

	if err := s.backfillClassData(); err != nil {
		return err
	}

	if _, err := s.DB.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_classes_code_unique
		ON classes(code)
		WHERE code <> ''
	`); err != nil {
		return fmt.Errorf("create unique class code index: %w", err)
	}

	if err := s.ensureUserColumns(); err != nil {
		return err
	}

	if err := s.ensureActivationBatchGradeColumn(); err != nil {
		return err
	}

	// Passwords are no longer recoverable. Remove the legacy encrypted copies
	// from upgraded databases; the application never reads this column again.
	if _, err := s.DB.Exec(`UPDATE users SET password_not_hashed = '' WHERE password_not_hashed <> ''`); err != nil {
		return fmt.Errorf("clear legacy password copies: %w", err)
	}

	if err := s.migrateLegacyUserData(); err != nil {
		return err
	}

	if err := s.ensureUserEmailIndex(); err != nil {
		return err
	}

	return nil
}

func (s *Store) hasColumn(table, column string) (bool, error) {
	rows, err := s.DB.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, fmt.Errorf("inspect %s schema: %w", table, err)
	}
	defer rows.Close()

	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, fmt.Errorf("scan %s schema: %w", table, err)
		}
		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate %s schema: %w", table, err)
	}
	return false, nil
}

func (s *Store) ensureColumn(table, column, definition string) error {
	exists, err := s.hasColumn(table, column)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	if _, err := s.DB.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + definition); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	return nil
}

// ensureAssetHiddenColumn upgrades databases created before soft-delete
// support. SQLite has no ADD COLUMN IF NOT EXISTS, so inspect the schema first.
func (s *Store) ensureActivationBatchGradeColumn() error {
	return s.ensureColumn("activation_batches", "grade", "TEXT NOT NULL DEFAULT ''")
}

func (s *Store) ensureAssetHiddenColumn() error {
	return s.ensureColumn("assets", "hidden", "INTEGER NOT NULL DEFAULT 0")
}

func (s *Store) ensureClassColumns() error {
	columns := []struct {
		name       string
		definition string
	}{
		{"student_name", "TEXT NOT NULL DEFAULT ''"},
		{"school_id", "INTEGER NOT NULL DEFAULT 0"},
		{"paralelo", "TEXT NOT NULL DEFAULT ''"},
		{"code", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, column := range columns {
		if err := s.ensureColumn("classes", column.name, column.definition); err != nil {
			return err
		}
	}
	return nil
}

// backfillClassData upgrades classes created before school/paralelo/code support.
// Existing classes keep their name for both roles and receive a fresh code.
func (s *Store) backfillClassData() error {
	if _, err := s.DB.Exec(`
		UPDATE classes
		SET student_name = name
		WHERE student_name = ''
	`); err != nil {
		return fmt.Errorf("backfill class student names: %w", err)
	}

	rows, err := s.DB.Query(`SELECT id FROM classes WHERE code = ''`)
	if err != nil {
		return fmt.Errorf("find classes without code: %w", err)
	}
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan class without code: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate classes without code: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close classes without code: %w", err)
	}

	for _, id := range ids {
		code, err := generateUniqueClassCode(s.DB)
		if err != nil {
			return fmt.Errorf("generate class code for %d: %w", id, err)
		}
		if _, err := s.DB.Exec(`UPDATE classes SET code = ? WHERE id = ?`, code, id); err != nil {
			return fmt.Errorf("backfill class code for %d: %w", id, err)
		}
	}
	return nil
}

func (s *Store) ensureUserColumns() error {
	columns := []struct {
		name       string
		definition string
	}{
		{"password_not_hashed", "TEXT NOT NULL DEFAULT ''"},
		{"second_name", "TEXT NOT NULL DEFAULT ''"},
		{"first_last_name", "TEXT NOT NULL DEFAULT ''"},
		{"second_last_name", "TEXT NOT NULL DEFAULT ''"},
		{"email_verified", "INTEGER NOT NULL DEFAULT 1"},
		{"verification_code_hash", "TEXT NOT NULL DEFAULT ''"},
		{"verification_expires_at", "TEXT NOT NULL DEFAULT ''"},
		{"reset_code_hash", "TEXT NOT NULL DEFAULT ''"},
		{"reset_expires_at", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, column := range columns {
		if err := s.ensureColumn("users", column.name, column.definition); err != nil {
			return err
		}
	}
	return nil
}

// migrateLegacyUserData copies the old single school/grade columns and the old
// last_name column into the new normalized tables. Existing accounts are
// treated as verified so they can still sign in.
func (s *Store) migrateLegacyUserData() error {
	hasLastName, err := s.hasColumn("users", "last_name")
	if err != nil {
		return err
	}
	if hasLastName {
		if _, err := s.DB.Exec(`
			UPDATE users
			SET first_last_name = last_name
			WHERE first_last_name = '' AND last_name <> ''
		`); err != nil {
			return fmt.Errorf("migrate last_name: %w", err)
		}
	}

	hasSchool, err := s.hasColumn("users", "school")
	if err != nil {
		return err
	}
	hasGrade, err := s.hasColumn("users", "grade")
	if err != nil {
		return err
	}

	if hasSchool {
		if _, err := s.DB.Exec(`
			INSERT OR IGNORE INTO schools (name)
			SELECT DISTINCT TRIM(school)
			FROM users
			WHERE TRIM(school) <> ''
		`); err != nil {
			return fmt.Errorf("migrate schools: %w", err)
		}
		if _, err := s.DB.Exec(`
			INSERT OR IGNORE INTO user_schools (username, school_id)
			SELECT u.username, s.id
			FROM users u
			JOIN schools s ON LOWER(s.name) = LOWER(TRIM(u.school))
			WHERE TRIM(u.school) <> ''
		`); err != nil {
			return fmt.Errorf("migrate user schools: %w", err)
		}
	}
	if hasGrade {
		if _, err := s.DB.Exec(`
			INSERT OR IGNORE INTO user_grades (username, grade)
			SELECT username, TRIM(grade)
			FROM users
			WHERE TRIM(grade) <> ''
		`); err != nil {
			return fmt.Errorf("migrate user grades: %w", err)
		}
	}
	return nil
}

// ensureUserEmailIndex creates a case-insensitive unique index when the data
// allows it. Legacy databases with duplicate emails keep a lookup index and the
// application still rejects duplicate sign-ups. New databases get uniqueness.
func (s *Store) ensureUserEmailIndex() error {
	var duplicates int
	if err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM (
			SELECT LOWER(email)
			FROM users
			WHERE TRIM(email) <> ''
			GROUP BY LOWER(email)
			HAVING COUNT(*) > 1
		)
	`).Scan(&duplicates); err != nil {
		return fmt.Errorf("check duplicate emails: %w", err)
	}

	if duplicates > 0 {
		slog.Warn("database.duplicate_emails", "count", duplicates)
		if _, err := s.DB.Exec(`CREATE INDEX IF NOT EXISTS idx_users_email_lookup ON users(email COLLATE NOCASE)`); err != nil {
			return fmt.Errorf("create email lookup index: %w", err)
		}
		return nil
	}

	if _, err := s.DB.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_users_email_unique
		ON users(email COLLATE NOCASE)
		WHERE TRIM(email) <> ''
	`); err != nil {
		return fmt.Errorf("create unique email index: %w", err)
	}
	return nil
}
