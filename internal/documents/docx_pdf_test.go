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

func TestDOCXUsesSavedSectionOrderWithoutDroppingAcademicRecords(t *testing.T) {
	p := sampleProfile()
	p.PersonalInformation.PhonePrefix = "+61"
	p.PersonalInformation.Phone = "123456789"
	p.ExperienceDetails[0].Location = "Original work location"
	p.EducationDetails[0].StartDate = "2014-09"
	p.EducationDetails[0].Thesis = "Supplied thesis"
	p.Skills = []string{"Clinical planning"}
	p.Certifications = []domain.Certification{{Name: "Original credential", Issuer: "Supplied board", Date: "2019", Link: "https://example.org/licence"}}
	p.Projects = []domain.Project{{Name: "Community project", Description: "Supported local families", Technologies: []string{"Scheduling tool"}, Link: "https://example.org/project"}}
	p.Publications = []domain.Publication{{Authors: "Original authors", Title: "Research paper", Journal: "Supplied journal", Year: "2020", DOI: "10.1234/record", Status: "Published"}}
	p.Presentations = []domain.Presentation{{Year: "2021", Title: "Conference talk", Conference: "Annual meeting", Role: "Speaker"}}
	p.Grants = []domain.Grant{{Year: "2022", Funder: "Supplied funder", Project: "Funded study", Amount: "About 10000"}}
	p.Languages = []domain.Language{{Language: "Spanish", Proficiency: "Native"}}

	for _, priority := range [][]string{
		{"education", "publications", "grants", "presentations", "experience"},
		{"summary", "certifications", "experience", "skills", "education"},
	} {
		lines, err := resumeDOCXLinesInOrder(p, priority)
		require.NoError(t, err)
		data, err := BuildDOCX(lines, ResumeLinks(p))
		require.NoError(t, err)
		got, links, err := ReadDOCX(data)
		require.NoError(t, err)
		require.Equal(t, append(lines, "LinkedIn"), got)
		require.Equal(t, ResumeLinks(p), links)
		text := strings.Join(got, "\n")
		for _, fact := range []string{
			"+61123456789", "Original work location", "2014-09", "Supplied thesis",
			"Original authors", "Research paper", "Supplied journal", "10.1234/record", "Published",
			"Conference talk", "Annual meeting", "Speaker", "Supplied funder", "Funded study", "About 10000",
			"Community project", "Supported local families", "Scheduling tool", "https://example.org/project",
			"Original credential", "Supplied board", "https://example.org/licence", "Spanish", "Native", "日本語の説明",
		} {
			require.Contains(t, text, fact)
		}
		markers := map[string]string{
			"summary": "Nurse & educator", "education": "University", "publications": "Research paper",
			"grants": "Supplied funder", "presentations": "Conference talk", "experience": "Hospital",
			"certifications": "Original credential", "skills": "Clinical planning",
		}
		last := -1
		for _, section := range priority {
			at := strings.Index(text, markers[section])
			require.Greater(t, at, last, section)
			last = at
		}
		require.Less(t, strings.Index(text, "2019 - 2021"), strings.Index(text, "2021 - Present"), "never reorder roles within a section")
	}

	legacy, err := resumeDOCXLinesInOrder(p, nil)
	require.NoError(t, err)
	require.Equal(t, ResumeLines(p), legacy, "old snapshots keep their historical DOCX layout")
	for _, invalid := range [][]string{{"unknown"}, {"skills", "skills"}} {
		_, err := resumeDOCXLinesInOrder(p, invalid)
		require.Error(t, err, "invalid saved order must not silently fall back")
	}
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

func TestPDFTextLimitDoesNotReportPartialSuccess(t *testing.T) {
	data := minimalPDF([]string{"First", "Second"})
	one := verifyWithTextLimit(minimalPDF([]string{"First"}), nil, 0, 10)
	assert.True(t, one.Extracted)
	report := verifyWithTextLimit(data, []string{"First", "Second"}, 0, 10)
	assert.False(t, report.Extracted)
	assert.False(t, report.Rejected())
	assert.Equal(t, []string{"warning:text_limit"}, issueCodes(report))
	assert.True(t, VerifyPDF(data, nil, 0).Extracted)
	assert.True(t, verifyWithTextLimit(data, nil, 5, 10).Rejected())
}

func TestPDFComparisonBudget(t *testing.T) {
	data := minimalPDF([]string{"Candidate"})
	fields := strings.Fields(strings.Repeat("missing ", 10000))
	report := VerifyPDF(data, fields, MaxVerifiedPDFBytes)
	require.Len(t, report.Issues, 33)
	assert.Equal(t, "missing_text", report.Issues[0].Code)
	assert.Equal(t, "comparison_limit", report.Issues[32].Code)
	assert.False(t, report.Rejected())
	assert.Len(t, VerifyPDF(data, fields[:32], MaxVerifiedPDFBytes).Issues, 32)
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
