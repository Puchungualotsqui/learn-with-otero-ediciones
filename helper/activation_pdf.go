package helper

import (
	"bytes"
	"fmt"
	"strings"
)

const (
	activationPDFPageWidth  = 595.0
	activationPDFPageHeight = 841.89
	activationPDFMargin     = 36.0
	activationPDFColumns    = 5
	activationPDFRows       = 12
	activationPDFGapX       = 8.0
	activationPDFGapY       = 10.0
)

func activationPDFLabelWidth() float64 {
	return (activationPDFPageWidth - 2*activationPDFMargin - float64(activationPDFColumns-1)*activationPDFGapX) / float64(activationPDFColumns)
}

func activationPDFLabelHeight() float64 {
	return (activationPDFPageHeight - 2*activationPDFMargin - float64(activationPDFRows-1)*activationPDFGapY) / float64(activationPDFRows)
}

func pdfEscapeText(value string) string {
	return strings.NewReplacer(
		`\`, `\\`,
		`(`, `\(`,
		`)`, `\)`,
	).Replace(value)
}

func activationPDFPageStream(codes []string, subject, grade string) string {
	var stream strings.Builder
	stream.WriteString("q\n")
	stream.WriteString("0.5 w\n")
	stream.WriteString("0.5 G\n")
	stream.WriteString("0 g\n")
	stream.WriteString("[2 2] 0 d\n")

	labelW := activationPDFLabelWidth()
	labelH := activationPDFLabelHeight()

	// Page-level corner label so the printed sheet identifies its materia/grade.
	corner := subject
	if grade != "" {
		if corner != "" {
			corner += " - "
		}
		corner += gradeLabel(grade)
	}
	if corner != "" {
		fmt.Fprintf(&stream, "BT /F1 9 Tf %.2f %.2f Td (%s) Tj ET\n",
			activationPDFMargin, activationPDFPageHeight-activationPDFMargin+2,
			pdfEscapeText(corner))
	}

	for i, code := range codes {
		col := i % activationPDFColumns
		row := i / activationPDFColumns
		x := activationPDFMargin + float64(col)*(labelW+activationPDFGapX)
		yTop := activationPDFPageHeight - activationPDFMargin - float64(row)*(labelH+activationPDFGapY)
		y := yTop - labelH

		fmt.Fprintf(&stream, "%.2f %.2f %.2f %.2f re S\n", x, y, labelW, labelH)

		fontSize := 11.0
		if len(code) > 0 {
			maxFont := (labelW - 10) / (float64(len(code)) * 0.6)
			if maxFont < fontSize {
				fontSize = maxFont
			}
			if fontSize < 6 {
				fontSize = 6
			}
		}
		textWidth := float64(len(code)) * 0.6 * fontSize
		textX := x + (labelW-textWidth)/2
		textY := y + (labelH-fontSize)/2 + fontSize*0.22
		fmt.Fprintf(&stream, "BT /F1 %.2f Tf %.2f %.2f Td (%s) Tj ET\n",
			fontSize, textX, textY, pdfEscapeText(code))

		// Very small materia/grade marker inside the code square.
		if marker := codeMarker(subject, grade); marker != "" {
			markerSize := 5.0
			markerWidth := float64(len(marker)) * 0.6 * markerSize
			markerX := x + labelW - markerWidth - 3
			markerY := y + labelH - markerSize - 2
			fmt.Fprintf(&stream, "BT /F1 %.2f Tf %.2f %.2f Td (%s) Tj ET\n",
				markerSize, markerX, markerY, pdfEscapeText(marker))
		}
	}

	stream.WriteString("Q\n")
	return stream.String()
}

func gradeLabel(grade string) string {
	switch grade {
	case "1primaria":
		return "1° de Primaria"
	case "2primaria":
		return "2° de Primaria"
	case "3primaria":
		return "3° de Primaria"
	case "4primaria":
		return "4° de Primaria"
	case "5primaria":
		return "5° de Primaria"
	case "6primaria":
		return "6° de Primaria"
	case "1secundaria":
		return "1° de Secundaria"
	case "2secundaria":
		return "2° de Secundaria"
	case "3secundaria":
		return "3° de Secundaria"
	case "4secundaria":
		return "4° de Secundaria"
	case "5secundaria":
		return "5° de Secundaria"
	case "6secundaria":
		return "6° de Secundaria"
	default:
		return grade
	}
}

func codeMarker(subject, grade string) string {
	marker := ""
	if subject != "" {
		marker = strings.ToUpper(string([]rune(subject)[0]))
	}
	num := ""
	for _, r := range grade {
		if r >= '0' && r <= '9' {
			num += string(r)
		} else {
			break
		}
	}
	marker += num
	if strings.Contains(grade, "primaria") {
		marker += "p"
	} else if strings.Contains(grade, "secundaria") {
		marker += "s"
	}
	return marker
}

// RenderActivationCodesPDF creates a printable A4 PDF with activation codes
// arranged in a spaced grid so each code can be cut out easily.
func RenderActivationCodesPDF(codes []string, subject, grade string) ([]byte, error) {
	pageCapacity := activationPDFColumns * activationPDFRows
	pageCount := 0
	if len(codes) == 0 {
		pageCount = 1
	} else {
		pageCount = (len(codes) + pageCapacity - 1) / pageCapacity
	}

	objects := make([][]byte, 1, 4+pageCount*2)
	objects = append(objects, nil, nil, []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Courier-Bold /Encoding /WinAnsiEncoding >>"))

	kids := make([]string, 0, pageCount)
	for page := 0; page < pageCount; page++ {
		pageObj := len(objects)
		objects = append(objects, nil)

		start := page * pageCapacity
		end := start + pageCapacity
		if end > len(codes) {
			end = len(codes)
		}
		var pageCodes []string
		if start < len(codes) {
			pageCodes = codes[start:end]
		}

		stream := activationPDFPageStream(pageCodes, subject, grade)
		contentObj := len(objects)
		objects = append(objects, []byte(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream)))
		kids = append(kids, fmt.Sprintf("%d 0 R", pageObj))

		objects[pageObj] = []byte(fmt.Sprintf(
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>",
			activationPDFPageWidth, activationPDFPageHeight, contentObj,
		))
	}

	objects[1] = []byte("<< /Type /Catalog /Pages 2 0 R >>")
	objects[2] = []byte(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pageCount))

	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")

	offsets := make([]int, len(objects))
	for i := 1; i < len(objects); i++ {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i, objects[i])
	}

	xrefOffset := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", len(objects))
	out.WriteString("0000000000 65535 f \n")
	for i := 1; i < len(objects); i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n", len(objects), xrefOffset)
	out.WriteString("%%EOF\n")

	return out.Bytes(), nil
}
