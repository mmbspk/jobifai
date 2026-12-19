package resume

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ledongthuc/pdf"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestResumePDFReadingOrderAndPagination(t *testing.T) {
	if os.Getenv("ROD_BROWSER_BIN") == "" {
		t.Skip("set ROD_BROWSER_BIN to run Chrome PDF tests")
	}
	p := &domain.ResumeProfile{
		PersonalInformation: domain.PersonalInformation{Name: "Ana", Surname: "Rivera", Email: "ana@example.org"},
		Skills:              []string{"Scheduling", "Client support"},
		ExperienceDetails: []domain.ExperienceDetail{
			{Position: "Coordinator", Company: "Harbor Ltd", Location: "Sydney, Australia", EmploymentPeriod: "Jan 2021 to Present", KeyResponsibilities: []string{"Planned weekly shifts"}},
			{Position: "Assistant", Company: "River Ltd", Location: "Perth, Australia", EmploymentPeriod: "2018 - 2020"},
		},
		EducationDetails: []domain.EducationDetail{{EducationLevel: "Bachelor of Arts", FieldOfStudy: "History", Institution: "City University", Location: "Melbourne, Australia", StartDate: "Sep 2014", YearOfCompletion: "2017"}},
	}
	// Leave room for only part of the first job and the degree on their preceding pages.
	css := `@page { size: 800px 600px; margin: 0; }
 * { margin:0; padding:0; font:16px/30px Arial; }
 header {height:400px}
 #work-experience::after {content:""; display:block; height:210px}
 `
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	renderer := NewPDFRenderer("")
	standard, err := renderer.RenderResume(ctx, p, "", "", nil)
	require.NoError(t, err)
	extracted, err := TextFromReader(bytes.NewReader(standard), "resume.pdf")
	require.NoError(t, err)
	for _, value := range []string{"ana@example.org", "Sydney, Australia", "Jan 2021 to Present", "Perth, Australia", "2018 - 2020", "City University", "Melbourne, Australia", "Sep 2014", "2017"} {
		require.Contains(t, strings.Join(strings.Fields(extracted), " "), value)
	}
	html, err := renderResumeHTML(p, css, DefaultSectionLabels())
	require.NoError(t, err)
	data, err := renderer.htmlToPDF(ctx, html)
	require.NoError(t, err)
	doc, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	require.Equal(t, 3, doc.NumPage())
	for i, want := range [][]string{
		{"Ana Rivera", "ana@example.org", "Scheduling", "Client support"},
		{"Coordinator", "Harbor Ltd", "Sydney, Australia", "Jan 2021 to Present", "Planned weekly shifts", "Assistant", "River Ltd", "Perth, Australia", "2018 - 2020"},
		{"Bachelor of Arts", "History", "City University", "Melbourne, Australia", "Sep 2014", "2017"},
	} {
		raw, err := doc.Page(i + 1).GetPlainText(nil)
		require.NoError(t, err)
		rest := strings.Join(strings.Fields(raw), "")
		for _, value := range want {
			var found bool
			_, rest, found = strings.Cut(rest, strings.ReplaceAll(value, " ", ""))
			require.Truef(t, found, "page %d missing or misplaced %q in %q", i+1, value, raw)
		}
	}
}
