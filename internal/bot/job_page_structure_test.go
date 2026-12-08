package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/jobpage"
)

type structureListingModel struct{ calls int }

func (m *structureListingModel) Propose(_ context.Context, s jobpage.Snapshot) (jobpage.Plan, error) {
	m.calls++
	return jobpage.Plan{Version: 1, SnapshotID: s.ID, DescriptionRefs: []string{s.Candidates[0]}}, nil
}
func (m *structureListingModel) Verify(_ context.Context, s jobpage.Snapshot, p jobpage.Plan) (jobpage.Verification, error) {
	m.calls++
	v := jobpage.Verification{SnapshotID: s.ID}
	for _, ref := range p.DescriptionRefs {
		v.Verdicts = append(v.Verdicts, jobpage.Verdict{Ref: ref, IsDescription: true, Supported: true, Complete: true})
	}
	return v, nil
}
func TestJobPageNativeStructureAbsenceReachesIndependentOwnedCapture(t *testing.T) {
	text := strings.Repeat("Build secure services and operate reliable production systems. ", 6)
	html := `<script type="application/ld+json">{"@type":"JobPosting","identifier":{"value":"12345678"},"title":"Engineer","hiringOrganization":{"name":"Acme"}}</script><div class="changed-outer-markup"><header><h1>Engineer</h1><small>Acme</small></header><div><h2>Responsibilities</h2><p>` + text + `</p></div><button onclick="window.applied=true">Easy Apply</button></div>`
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/12345678/")
	job := linkedInJob{ID: "12345678", URL: "https://www.linkedin.com/jobs/view/12345678/", Title: "Engineer", Company: "Acme"}
	native, err := evalLinkedInJob(page, job.ID, false, false, job)
	require.NoError(t, err)
	require.True(t, linkedInStructureMissing(native), "%+v", native)
	model := &structureListingModel{}
	reader := jobpage.NewReader(nil, func(context.Context) (jobpage.Config, error) {
		return jobpage.Config{Recovery: jobpage.ModeOn, Reuse: jobpage.ModeOn, Limits: jobpage.DefaultLimits()}, nil
	}, func(context.Context, jobpage.Limits) (jobpage.Model, error) { return model, nil })
	b := New(Config{UserID: "fixture-user", Platform: domain.PlatformLinkedIn, JobPageReader: reader})
	result, err := b.readAdaptiveLinkedInDescription(t.Context(), page, job)
	require.NoError(t, err)
	require.Equal(t, "unknown", result.Kind, "reading proof cannot grant a native Apply click")
	require.True(t, result.IdentityVerified)
	require.Equal(t, "Acme", result.Company)
	require.Contains(t, result.Description, "Build secure services")
	require.Equal(t, 2, model.calls)
	clicked, err := page.Eval(`()=>window.applied===true`)
	require.NoError(t, err)
	require.False(t, clicked.Value.Bool())
}
func TestJobPageNativeKnownConflictNeverEntersModelRecovery(t *testing.T) {
	for _, subject := range []string{"87654321", "12345678"} {
		t.Run(subject, func(t *testing.T) {
			company := "Acme"
			if subject == "12345678" {
				company = "Foreign Employer"
			}
			html := fmt.Sprintf(`<main data-job-id="%s"><h1>Engineer</h1><a aria-label="Company, %s.">%s</a><p>%s</p><button>Easy Apply</button></main>`, subject, company, company, strings.Repeat("Current complete role requirements. ", 6))
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/12345678/")
			reader := jobpage.NewReader(nil, func(context.Context) (jobpage.Config, error) {
				return jobpage.Config{Recovery: jobpage.ModeOn, Limits: jobpage.DefaultLimits()}, nil
			}, func(context.Context, jobpage.Limits) (jobpage.Model, error) {
				t.Fatal("known subject/company conflict must not ask a model")
				return nil, nil
			})
			b := New(Config{UserID: "fixture", Platform: domain.PlatformLinkedIn, JobPageReader: reader})
			_, err := b.readJobPage(t.Context(), page, domain.PlatformLinkedIn, linkedInJob{ID: "12345678", URL: "https://www.linkedin.com/jobs/view/12345678/", Title: "Engineer", Company: "Acme"})
			require.Equal(t, jobpage.FailureIdentity, jobpage.ErrorCode(err))
		})
	}
}

func TestJobPageNativeCompanySeparatorsDoNotCreateConflictingIdentity(t *testing.T) {
	for _, company := range []string{"Acme Inc.", "Acme Pty Ltd."} {
		t.Run(company, func(t *testing.T) {
			html := fmt.Sprintf(`<main data-job-id="12345678"><h1>Engineer</h1><div class="job-details-jobs-unified-top-card__company-name"><a aria-label="Company, %s.">%s</a></div><button onclick="window.applied=true">Easy Apply</button><section data-layout="changed-copy"><p>%s</p></section></main>`, company, company, strings.Repeat("Build secure engineering services for the current intended employer. ", 6))
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/12345678/")
			model := &structureListingModel{}
			reader := jobpage.NewReader(nil, func(context.Context) (jobpage.Config, error) {
				return jobpage.Config{Recovery: jobpage.ModeOn, Limits: jobpage.DefaultLimits()}, nil
			}, func(context.Context, jobpage.Limits) (jobpage.Model, error) { return model, nil })
			b := New(Config{UserID: "fixture", Platform: domain.PlatformLinkedIn, JobPageReader: reader})
			result, err := b.readJobPage(t.Context(), page, domain.PlatformLinkedIn, linkedInJob{ID: "12345678", URL: "https://www.linkedin.com/jobs/view/12345678/", Title: "Engineer", Company: company})
			require.NoError(t, err)
			require.Equal(t, company, result.Identity.Company)
			require.Contains(t, result.Description, "Build secure engineering services")
			require.Equal(t, 2, model.calls)
			clicked, err := page.Eval(`()=>window.applied===true`)
			require.NoError(t, err)
			require.False(t, clicked.Value.Bool())
		})
	}
	require.False(t, sameRecoveryCompany("Acme Inc.", "Acme Pty Ltd."), "legal suffixes remain significant")
}
