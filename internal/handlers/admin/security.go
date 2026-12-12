package admin

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
)

var errAdminPasswordNotConfigured = errors.New("ADMIN_PASSWORD not configured")

// verifyAdminPassword checks the value HTMX sends through hx-prompt.
func verifyAdminPassword(r *http.Request) error {
	expected := os.Getenv("ADMIN_PASSWORD")
	if expected == "" {
		return errAdminPasswordNotConfigured
	}

	entered := r.Header.Get("HX-Prompt")
	if subtle.ConstantTimeCompare([]byte(entered), []byte(expected)) != 1 {
		return errors.New("incorrect admin password")
	}
	return nil
}
