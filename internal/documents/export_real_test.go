package documents_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/resume"
)

func longProfile() *domain.ResumeProfile {
	p := &domain.ResumeProfile{
		PersonalInformation: domain.PersonalInformation{Name: "Ana", Surname: "Rivera", Email: "ana@example.org"},
		Summary:             "Coordinator with clients across several regions",
		Skills:              []string{"Scheduling", "Client support"},
		EducationDetails:    []domain.EducationDetail{{EducationLevel: "Bachelor of Arts", FieldOfStudy: "History", Institution: "City University", YearOfCompletion: "2017"}},
	}
	for i := 0; i < 14; i++ {
		p.ExperienceDetails = append(p.ExperienceDetails, domain.ExperienceDetail{
			Position:            fmt.Sprintf("Coordinator %d", i),
			Company:             fmt.Sprintf("Harbor Ltd %d", i),
			Location:            "Sydney, Australia",
			EmploymentPeriod:    fmt.Sprintf("Jan %d to Dec %d", 2000+i, 2000+i),
			KeyResponsibilities: []string{"Planned weekly shifts for the whole team", "Reported progress to clients each month"},
		})
	}
	return p
}

// Exercises the full export path with a real Chrome render, real SQLite, and
// the real resource service. Requires ROD_BROWSER_BIN.
func TestRealChromePDF_VerifiesInOrderAcrossPagesAndMetersLocalWork(t *testing.T) {
	if os.Getenv("ROD_BROWSER_BIN") == "" {
		t.Skip("set ROD_BROWSER_BIN to run Chrome PDF tests")
	}
	ctx := context.Background()
	svc, quotaSvc, resourceSvc, db, userID := newRealIntegrationService(t)
	svc.Renderer = resume.NewPDFRenderer(svc.StylesDir)
	svc.ServerWork = resourceSvc
	svc.Biller = nil
	profile := longProfile()
	svc.LoadProfile = func(string) (*domain.ResumeProfile, error) { return profile, nil }

	versionID, err := svc.CreateResumeFromProfile(ctx, userID, "Real", documents.RenderContext{Language: "en"})
	require.NoError(t, err)
	before, err := quotaSvc.RowForUser(userID)
	require.NoError(t, err)

	rep, err := svc.VerifyVersionPDF(ctx, userID, versionID)
	require.NoError(t, err)
	assert.False(t, rep.Rejected(), "%+v", rep.Issues)
	assert.True(t, rep.Extracted)
	assert.GreaterOrEqual(t, rep.Pages, 2, "long resume must paginate")
	assert.Empty(t, rep.Issues, "text must be present and in reading order across pages")

	docx, err := svc.DOCXBytes(ctx, userID, versionID)
	require.NoError(t, err)
	lines, _, err := documents.ReadDOCX(docx)
	require.NoError(t, err)
	assert.Equal(t, documents.ResumeLines(profile), lines[:len(documents.ResumeLines(profile))])

	var n int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM resource_usage_events WHERE user_id = ? AND unit = 'server_wall_ms' AND pricing_status = 'unpriced' AND work_category IN ('pdf_verification','docx_export')`, userID).Scan(&n))
	assert.Equal(t, 2, n, "local work is metered even though it is never charged")
	after, err := quotaSvc.RowForUser(userID)
	require.NoError(t, err)
	assert.Equal(t, before.TrialRemainingCredits, after.TrialRemainingCredits, "local work burns no credits")
}
