package helper

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// AddWatermarkToPDF adds a diagonal “NO A LA PIRATERIA” watermark across the
// PDF and returns the temporary output path.
func AddWatermarkToPDF(input io.Reader) (string, error) {
	tmpIn, err := os.CreateTemp("", "input-*.pdf")
	if err != nil {
		return "", fmt.Errorf("create input temp file: %w", err)
	}
	tmpName := tmpIn.Name()
	defer func() {
		_ = tmpIn.Close()
		_ = os.Remove(tmpName)
	}()

	if _, err := io.Copy(tmpIn, input); err != nil {
		return "", fmt.Errorf("copy input PDF: %w", err)
	}
	if err := tmpIn.Close(); err != nil {
		return "", fmt.Errorf("close input PDF: %w", err)
	}

	outPath := filepath.Join(os.TempDir(), fmt.Sprintf("watermarked-%d.pdf", time.Now().UnixNano()))

	cmd := exec.Command("qpdf",
		tmpName,
		"--overlay", "static/watermark.pdf", "--repeat=1",
		"--",
		outPath,
		"--linearize",
	)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		_ = os.Remove(outPath)
		return "", fmt.Errorf("qpdf error: %v, stderr: %s", err, stderr.String())
	}

	return outPath, nil
}
