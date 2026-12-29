package documents

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/ledongthuc/pdf"
)

// Severities distinguish a file a destination would refuse from one it would
// accept but may parse poorly. Local extraction never proves a vendor's
// parser will agree, so a clean report means "no local problem found".
const (
	PDFReject  = "reject"
	PDFWarning = "warning"
)

// PDFIssue is one verification finding.
type PDFIssue struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// PDFReport is the local verification of one finished file.
type PDFReport struct {
	Pages     int        `json:"pages"`
	Bytes     int        `json:"bytes"`
	Issues    []PDFIssue `json:"issues"`
	Extracted bool       `json:"extracted"`
}

// Rejected reports whether any finding would make a destination refuse the file.
func (r PDFReport) Rejected() bool {
	for _, i := range r.Issues {
		if i.Severity == PDFReject {
			return true
		}
	}
	return false
}

// VerifyPDF checks the actual bytes: file type, size limit, page count,
// readable text, and that the expected lines appear in order. maxBytes <= 0
// disables the size check. Extraction failure is a warning, not a rejection,
// because the destination may still accept the file.
func VerifyPDF(data []byte, expected []string, maxBytes int) PDFReport {
	return verifyWithTextLimit(data, expected, maxBytes, 4<<20)
}

// Bound retained plain text separately from compressed file size. The PDF
// library still allocates individual pages before returning them.
func verifyWithTextLimit(data []byte, expected []string, maxBytes, textLimit int) (result PDFReport) {
	defer func() {
		if recover() != nil {
			result = PDFReport{Bytes: len(data), Issues: []PDFIssue{{PDFReject, "unreadable", "invalid PDF structure"}}}
		}
	}()
	rep := PDFReport{Bytes: len(data)}
	add := func(sev, code, msg string) { rep.Issues = append(rep.Issues, PDFIssue{sev, code, msg}) }
	if len(data) == 0 {
		add(PDFReject, "empty", "the file is empty")
		return rep
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		add(PDFReject, "not_pdf", "the file is not a PDF")
		return rep
	}
	if maxBytes > 0 && len(data) > maxBytes {
		add(PDFReject, "too_large", fmt.Sprintf("the file is %d bytes; the limit is %d", len(data), maxBytes))
		return rep
	}
	pr, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		add(PDFReject, "unreadable", "the PDF structure could not be read")
		return rep
	}
	rep.Pages = pr.NumPage()
	if rep.Pages <= 0 || rep.Pages > 500 {
		add(PDFReject, "page_count", "PDF outside supported page range")
		return rep
	}
	var text strings.Builder
	for i := 1; i <= rep.Pages; i++ {
		page := pr.Page(i)
		if page.V.IsNull() {
			continue
		}
		t, err := page.GetPlainText(nil)
		if err != nil {
			add(PDFWarning, "page_text", fmt.Sprintf("text on page %d could not be extracted", i))
			continue
		}
		if len(t) >= textLimit-text.Len() {
			add(PDFWarning, "text_limit", "local text extraction limit reached; reading order is unverified")
			return rep
		}
		text.WriteString(t)
		text.WriteRune('\n')
	}
	got := normalizeSpace(text.String())
	if got == "" {
		add(PDFWarning, "no_text", "no readable text was found; the file may be image-only")
		return rep
	}
	rep.Extracted = true
	pos := 0
	// Limit repeated full-text searches when fields are missing. Retain
	// the first actionable findings and explicitly mark incomplete checks.
	misses := 0
	for _, line := range expected {
		if misses >= 32 {
			add(PDFWarning, "comparison_limit", "too many unmatched fields; remaining reading order is unverified")
			break
		}
		want := normalizeSpace(line)
		if want == "" {
			continue
		}
		i := strings.Index(got[pos:], want)
		if i < 0 {
			misses++
			if strings.Contains(got, want) {
				add(PDFWarning, "order", fmt.Sprintf("%q appears out of the expected reading order", truncate(line)))
			} else {
				add(PDFWarning, "missing_text", fmt.Sprintf("%q was not found in the extracted text", truncate(line)))
			}
			continue
		}
		pos += i + len(want)
	}
	return rep
}

func normalizeSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

func truncate(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}
