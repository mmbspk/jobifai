package documents

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func sampleProfile() *domain.ResumeProfile {
	return &domain.ResumeProfile{
		PersonalInformation: domain.PersonalInformation{Name: "Zoë", Surname: "Müller-Łukasiewicz", Email: "zoe@example.com", LinkedIn: "https://example.com/in/zoe?a=1&b=2"},
		Summary:             "Nurse & educator <10 years>",
		ExperienceDetails: []domain.ExperienceDetail{
			{Position: "Nurse", Company: "Hospital", EmploymentPeriod: "2019 - 2021", KeyResponsibilities: []string{"Cared for patients", "日本語の説明"}},
			{Position: "Nurse", Company: "Hospital", EmploymentPeriod: "2021 - Present"},
		},
		EducationDetails: []domain.EducationDetail{{EducationLevel: "Bachelor", Institution: "University", YearOfCompletion: "2018"}},
	}
}

func TestDOCXRoundTripPreservesTextOrderAndLinks(t *testing.T) {
	p := sampleProfile()
	data, err := BuildDOCX(ResumeLines(p), ResumeLinks(p))
	require.NoError(t, err)
	lines, links, err := ReadDOCX(data)
	require.NoError(t, err)
	want := append(ResumeLines(p), "LinkedIn")
	assert.Equal(t, want, lines)
	assert.Equal(t, []DocxLink{{"LinkedIn", "https://example.com/in/zoe?a=1&b=2"}}, links)
	assert.Contains(t, strings.Join(lines, "\n"), "Nurse & educator <10 years>")
}

func TestReadDOCXRejectsMalformedAndOversizedInput(t *testing.T) {
	_, _, err := ReadDOCX([]byte("not a zip"))
	assert.Error(t, err)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	_, _ = w.Write([]byte("<w:document><w:body><w:p><w:t>unclosed"))
	require.NoError(t, zw.Close())
	_, _, err = ReadDOCX(buf.Bytes())
	assert.Error(t, err)

	_, _, err = ReadDOCX(make([]byte, DocxMaxBytes+1))
	assert.ErrorContains(t, err, "larger")

	_, err = BuildDOCX(nil, nil)
	assert.Error(t, err)
}

// minimalPDF builds a valid one-page PDF per text line in the given order.
func minimalPDF(lines []string) []byte {
	var content strings.Builder
	content.WriteString("BT /F1 12 Tf 14 TL 50 750 Td\n")
	for _, l := range lines {
		content.WriteString("(" + strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(l) + ") Tj T*\n")
	}
	content.WriteString("ET")
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", content.Len(), content.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

func issueCodes(r PDFReport) []string {
	var out []string
	for _, i := range r.Issues {
		out = append(out, i.Severity+":"+i.Code)
	}
	return out
}

func TestVerifyPDF(t *testing.T) {
	expected := []string{"Jane Doe", "Registered Nurse", "City Hospital"}
	ok := VerifyPDF(minimalPDF(expected), expected, 1<<20)
	assert.Empty(t, ok.Issues, issueCodes(ok))
	assert.True(t, ok.Extracted)
	assert.Equal(t, 1, ok.Pages)

	reordered := VerifyPDF(minimalPDF([]string{"City Hospital", "Jane Doe", "Registered Nurse"}), expected, 0)
	assert.Contains(t, issueCodes(reordered), "warning:order")
	assert.False(t, reordered.Rejected(), "a reading-order problem is a warning, not a rejection")

	missing := VerifyPDF(minimalPDF([]string{"Jane Doe"}), expected, 0)
	assert.Contains(t, issueCodes(missing), "warning:missing_text")

	big := VerifyPDF(minimalPDF(expected), expected, 100)
	assert.True(t, big.Rejected())
	assert.Contains(t, issueCodes(big), "reject:too_large")
}

func TestVerifyPDFRejectsWrongOrBrokenFiles(t *testing.T) {
	assert.Contains(t, issueCodes(VerifyPDF(nil, nil, 0)), "reject:empty")
	assert.Contains(t, issueCodes(VerifyPDF([]byte("PK\x03\x04docx"), nil, 0)), "reject:not_pdf")
	assert.Contains(t, issueCodes(VerifyPDF([]byte("%PDF-1.4 garbage"), nil, 0)), "reject:unreadable")
}
