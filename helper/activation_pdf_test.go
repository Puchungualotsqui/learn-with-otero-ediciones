package helper

import (
	"fmt"
	"strings"
	"testing"
)

func TestRenderActivationCodesPDF(t *testing.T) {
	pdf, err := RenderActivationCodesPDF([]string{"ABCDEFGHJKLM", "23456789ABCD"}, "literatura", "1primaria")
	if err != nil {
		t.Fatal(err)
	}
	body := string(pdf)
	if !strings.HasPrefix(body, "%PDF-1.4") || !strings.Contains(body, "%%EOF") || !strings.Contains(body, "startxref") {
		t.Fatalf("not a valid-looking PDF: %q", body[:40])
	}
	if !strings.Contains(body, "/Count 1") {
		t.Fatal("expected one page")
	}
	if !strings.Contains(body, "ABCDEFGHJKLM") || !strings.Contains(body, "23456789ABCD") {
		t.Fatal("PDF does not contain the activation codes")
	}

	many := make([]string, 61)
	for i := range many {
		many[i] = fmt.Sprintf("CODE%08d", i)
	}
	pdf, err = RenderActivationCodesPDF(many, "literatura", "1primaria")
	if err != nil {
		t.Fatal(err)
	}
	body = string(pdf)
	if !strings.Contains(body, "/Count 2") {
		t.Fatal("expected 61 codes to span two pages")
	}
	if !strings.Contains(body, many[60]) {
		t.Fatal("last code missing from multi-page PDF")
	}

	empty, err := RenderActivationCodesPDF(nil, "literatura", "1primaria")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(empty), "%PDF-1.4") || !strings.Contains(string(empty), "/Count 1") {
		t.Fatal("empty export should still produce a valid one-page PDF")
	}
}
