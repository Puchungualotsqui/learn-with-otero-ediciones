package helper

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
)

// SafeURL only allows links that cannot execute script. Content URLs are
// normally B2 URLs; anything else becomes a harmless anchor.
func SafeURL(raw string) string {
	if raw == "" {
		return "#"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "#"
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return raw
	case "":
		if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
			return raw
		}
	}
	return "#"
}

// StorageSegment turns a username into a stable path segment that is safe for
// B2 URLs and cannot collide with another user's folder.
func StorageSegment(value string) string {
	clean := strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	for _, r := range clean {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		}
	}
	base := strings.Trim(b.String(), ".")
	if base == "" {
		base = "user"
	}
	if len(base) > 40 {
		base = base[:40]
	}

	sum := sha256.Sum256([]byte(value))
	return base + "-" + hex.EncodeToString(sum[:4])
}
