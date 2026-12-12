package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"frontend/database/models"
	"frontend/helper"
	"frontend/storage"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

type AssetSyncStats struct {
	Listed  int
	Created int
	Updated int
	Hidden  int
}

type assetRow struct {
	ID                  int
	Subject             string
	Grade               string
	Name                string
	OriginalName        string
	URL                 string
	StudentVisibility   bool
	ProfessorVisibility bool
	Hidden              bool
}

func (s *Store) CreateAsset(
	storage *storage.B2Storage,
	subject, grade, fileName string,
	studentVisibility, professorVisibility bool,
	file io.Reader,
) (*models.Asset, error) {
	watermarkedPath, err := helper.AddWatermarkToPDF(file)
	if err != nil {
		return nil, fmt.Errorf("failed to watermark PDF: %w", err)
	}
	defer os.Remove(watermarkedPath)

	f, err := os.Open(watermarkedPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open watermarked PDF: %w", err)
	}
	defer f.Close()

	safeName := helper.NormalizeFilename(fileName)
	if !strings.HasSuffix(strings.ToLower(safeName), ".pdf") {
		safeName += ".pdf"
	}

	storageKey := fmt.Sprintf("recursos/%s/%s/%s/%s", subject, grade, helper.UniqueStorageSegment(), safeName)

	url, err := storage.UploadPrivateFile(context.Background(), storageKey, f)
	if err != nil {
		return nil, fmt.Errorf("failed to upload asset to storage: %w", err)
	}

	asset := &models.Asset{
		Name:                strings.TrimSuffix(safeName, ".pdf"),
		OriginalName:        storageKey,
		Url:                 url,
		StudentVisibility:   studentVisibility,
		ProfessorVisibility: professorVisibility,
	}

	_, err = s.DB.Exec(`
		INSERT INTO assets (
			subject, grade, name, original_name, url,
			student_visibility, professor_visibility, hidden
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT(subject, grade, name) DO UPDATE SET
			original_name = excluded.original_name,
			url = excluded.url,
			student_visibility = excluded.student_visibility,
			professor_visibility = excluded.professor_visibility,
			hidden = 0
	`,
		subject,
		grade,
		asset.Name,
		asset.OriginalName,
		asset.Url,
		boolToInt(asset.StudentVisibility),
		boolToInt(asset.ProfessorVisibility),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to save asset metadata: %w", err)
	}

	return asset, nil
}

func (s *Store) UpdateAssetVisibility(subject, grade, name, target string, visible bool) error {
	col := ""
	switch target {
	case "student":
		col = "student_visibility"
	case "professor":
		col = "professor_visibility"
	default:
		return nil
	}

	_, err := s.DB.Exec(`
		UPDATE assets
		SET `+col+` = ?
		WHERE subject = ? AND grade = ? AND name = ? AND hidden = 0
	`, boolToInt(visible), subject, grade, name)

	return err
}

func (s *Store) ListAssets(subject, grade string) ([]*models.Asset, error) {
	rows, err := s.DB.Query(`
		SELECT name, original_name, url, student_visibility, professor_visibility
		FROM assets
		WHERE subject = ? AND grade = ? AND hidden = 0
		ORDER BY name ASC
	`, subject, grade)
	if err != nil {
		return nil, fmt.Errorf("query assets: %w", err)
	}
	defer rows.Close()

	assets := make([]*models.Asset, 0)
	for rows.Next() {
		var a models.Asset
		var studentVis int
		var professorVis int

		if err := rows.Scan(&a.Name, &a.OriginalName, &a.Url, &studentVis, &professorVis); err != nil {
			return nil, fmt.Errorf("scan asset: %w", err)
		}

		a.StudentVisibility = studentVis != 0
		a.ProfessorVisibility = professorVis != 0
		assets = append(assets, &a)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate assets: %w", err)
	}

	return assets, nil
}

func (s *Store) GetAsset(subject, grade, name string) (*models.Asset, error) {
	row := s.DB.QueryRow(`
		SELECT name, original_name, url, student_visibility, professor_visibility
		FROM assets
		WHERE subject = ? AND grade = ? AND name = ? AND hidden = 0
	`, subject, grade, name)

	var a models.Asset
	var studentVis int
	var professorVis int

	err := row.Scan(&a.Name, &a.OriginalName, &a.Url, &studentVis, &professorVis)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("asset not found")
		}
		return nil, fmt.Errorf("get asset: %w", err)
	}

	a.StudentVisibility = studentVis != 0
	a.ProfessorVisibility = professorVis != 0
	return &a, nil
}

// VisibleAssetGrades returns the set of subject/grade pairs that have at least
// one visible, valid (PDF) resource for the given role. It lets the home page
// hide the "Recursos" tab for classes that have nothing to show.
func (s *Store) VisibleAssetGrades(professor bool) (map[string]struct{}, error) {
	flag := 0
	if professor {
		flag = 1
	}

	rows, err := s.DB.Query(`
		SELECT DISTINCT subject, grade
		FROM assets
		WHERE hidden = 0
		  AND lower(original_name) LIKE '%.pdf'
		  AND (
			(? = 1 AND professor_visibility = 1)
			OR (? = 0 AND student_visibility = 1)
		  )
	`, flag, flag)
	if err != nil {
		return nil, fmt.Errorf("query visible asset grades: %w", err)
	}
	defer rows.Close()

	result := make(map[string]struct{})
	for rows.Next() {
		var subject, grade string
		if err := rows.Scan(&subject, &grade); err != nil {
			return nil, fmt.Errorf("scan visible asset grade: %w", err)
		}
		result[subject+"\x00"+grade] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate visible asset grades: %w", err)
	}

	return result, nil
}

// ArchiveAsset removes an asset from the visible UI without touching the B2
// object. The metadata name is marked as archived and the row is hidden.
func (s *Store) ArchiveAsset(subject, grade, name string) error {
	res, err := s.DB.Exec(`
		UPDATE assets
		SET hidden = 1, name = name || ' (archived)'
		WHERE subject = ? AND grade = ? AND name = ? AND hidden = 0
	`, subject, grade, name)
	if err != nil {
		return fmt.Errorf("archive asset: %w", err)
	}

	rows, err := res.RowsAffected()
	if err == nil && rows == 0 {
		return fmt.Errorf("asset not found")
	}
	return nil
}

func (s *Store) listAssetRows() ([]*assetRow, error) {
	rows, err := s.DB.Query(`
		SELECT id, subject, grade, name, original_name, url,
		       student_visibility, professor_visibility, hidden
		FROM assets
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list asset rows: %w", err)
	}
	defer rows.Close()

	result := make([]*assetRow, 0)
	for rows.Next() {
		var row assetRow
		var studentVis, professorVis, hidden int
		if err := rows.Scan(
			&row.ID, &row.Subject, &row.Grade, &row.Name, &row.OriginalName, &row.URL,
			&studentVis, &professorVis, &hidden,
		); err != nil {
			return nil, fmt.Errorf("scan asset row: %w", err)
		}
		row.StudentVisibility = studentVis != 0
		row.ProfessorVisibility = professorVis != 0
		row.Hidden = hidden != 0
		result = append(result, &row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate asset rows: %w", err)
	}
	return result, nil
}

// RefreshAssets reconciles the assets table with one private-bucket listing.
// It never deletes B2 objects: existing rows keep their visibility, hidden
// state, and display name; missing objects are hidden rather than removed.
func (s *Store) RefreshAssets(storage *storage.B2Storage) (AssetSyncStats, error) {
	stats := AssetSyncStats{}

	files, err := storage.ListFiles("recursos/")
	if err != nil {
		return stats, fmt.Errorf("list resources: %w", err)
	}
	stats.Listed = len(files)

	rows, err := s.listAssetRows()
	if err != nil {
		return stats, err
	}

	// A listing can be temporarily empty because of a transient storage or
	// configuration problem. Do not hide the entire catalog in that case.
	if len(files) == 0 && len(rows) > 0 {
		return stats, fmt.Errorf("refusing to hide assets: B2 returned no files for recursos/")
	}

	byKey := make(map[string]*assetRow, len(rows))
	names := make(map[string]map[string]struct{})
	for _, row := range rows {
		byKey[row.OriginalName] = row
		nameKey := row.Subject + "\x00" + row.Grade
		if names[nameKey] == nil {
			names[nameKey] = make(map[string]struct{})
		}
		names[nameKey][row.Name] = struct{}{}
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return stats, err
	}
	defer tx.Rollback()

	updateURL, err := tx.Prepare(`UPDATE assets SET url = ? WHERE id = ?`)
	if err != nil {
		return stats, err
	}
	defer updateURL.Close()

	insert, err := tx.Prepare(`
		INSERT INTO assets (
			subject, grade, name, original_name, url,
			student_visibility, professor_visibility, hidden
		)
		VALUES (?, ?, ?, ?, ?, 0, 0, 0)
	`)
	if err != nil {
		return stats, err
	}
	defer insert.Close()

	hide, err := tx.Prepare(`UPDATE assets SET hidden = 1 WHERE id = ?`)
	if err != nil {
		return stats, err
	}
	defer hide.Close()

	seen := make(map[string]struct{}, len(files))
	for _, file := range files {
		subject, grade, filename, ok := parseAssetKey(file.FileName)
		if !ok || !strings.EqualFold(filepath.Ext(filename), ".pdf") {
			continue
		}

		seen[file.FileName] = struct{}{}
		if row, exists := byKey[file.FileName]; exists {
			if row.URL != file.DownloadURL {
				if _, err := updateURL.Exec(file.DownloadURL, row.ID); err != nil {
					return stats, fmt.Errorf("update asset %d: %w", row.ID, err)
				}
				stats.Updated++
			}
			continue
		}

		name := displayName(filename)
		nameKey := subject + "\x00" + grade
		if names[nameKey] == nil {
			names[nameKey] = make(map[string]struct{})
		}
		if _, exists := names[nameKey][name]; exists {
			name = name + "-" + shortKeyHash(file.FileName)
		}

		if _, err := insert.Exec(subject, grade, name, file.FileName, file.DownloadURL); err != nil {
			return stats, fmt.Errorf("insert asset %s: %w", file.FileName, err)
		}
		names[nameKey][name] = struct{}{}
		stats.Created++
	}

	for _, row := range rows {
		if _, exists := seen[row.OriginalName]; exists || row.Hidden {
			continue
		}
		if _, err := hide.Exec(row.ID); err != nil {
			return stats, fmt.Errorf("hide missing asset %d: %w", row.ID, err)
		}
		stats.Hidden++
	}

	if err := tx.Commit(); err != nil {
		return stats, err
	}
	return stats, nil
}

func parseAssetKey(key string) (subject, grade, filename string, ok bool) {
	parts := strings.Split(key, "/")
	if len(parts) < 4 || parts[0] != "recursos" {
		return "", "", "", false
	}
	subject = parts[1]
	grade = parts[2]
	filename = parts[len(parts)-1]
	if subject == "" || grade == "" || filename == "" {
		return "", "", "", false
	}
	return subject, grade, filename, true
}

func displayName(filename string) string {
	name := strings.TrimSuffix(filename, filepath.Ext(filename))
	if len(name) > 15 && name[14] == '-' && isDigits(name[:14]) {
		name = name[15:]
	}
	if name == "" {
		return "document"
	}
	return name
}

func isDigits(value string) bool {
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func shortKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:4])
}

func FilterInvalidAssets(assets []*models.Asset, isProfessor bool) []*models.Asset {
	var validExtensions = []string{".pdf"}
	filtered := make([]*models.Asset, 0, len(assets))

	for _, asset := range assets {
		ext := strings.ToLower(filepath.Ext(asset.OriginalName))
		if !slices.Contains(validExtensions, ext) {
			continue
		}

		isVisible := (isProfessor && asset.ProfessorVisibility) || (!isProfessor && asset.StudentVisibility)
		if isVisible {
			filtered = append(filtered, asset)
		}
	}

	return filtered
}
