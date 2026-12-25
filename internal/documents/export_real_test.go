package documents_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/resume"
)

func TestRealChromePrioritisedSectionsUseStoredReadingOrder(t *testing.T) {
	if os.Getenv("ROD_BROWSER_BIN") == "" {
		t.Skip("set ROD_BROWSER_BIN to run Chrome PDF tests")
	}
	for _, regulated := range []bool{false, true} {
		t.Run(fmt.Sprintf("regulated=%t", regulated), func(t *testing.T) {
			ctx := context.Background()
			svc, _, _, _, userID := newRealIntegrationService(t)
			svc.Renderer = resume.NewPDFRenderer(svc.StylesDir)
			svc.Biller = nil
			profile := longProfile()
			profile.ExperienceDetails = []domain.ExperienceDetail{{
				Position: "Placement", Company: "Local clinic",
				KeyResponsibilities: []string{"Supported patient appointments"},
			}}
			if regulated {
				profile.Certifications = []domain.Certification{{Name: "Registered Nurse", Issuer: "Nursing Board", Date: "2025"}}
			}
			svc.LoadProfile = func(string) (*domain.ResumeProfile, error) { return profile, nil }
			id, err := svc.CreateResumeFromProfile(ctx, userID, "Ordered", documents.RenderContext{Language: "en"})
			require.NoError(t, err)
			_, _, row, err := svc.Store.GetVersionRow(ctx, userID, id)
			require.NoError(t, err)
			snap, err := documents.ParseRenderSnapshot(row.RenderSnapshotJSON)
			require.NoError(t, err)
			require.NotEmpty(t, snap.SectionOrder)

			data, _, _, err := svc.PDFBytes(ctx, userID, id)
			require.NoError(t, err)
			text, err := resume.TextFromReader(bytes.NewReader(data), "resume.pdf")
			require.NoError(t, err)
			first := "City University"
			if regulated {
				first = "Registered Nurse"
			}
			require.Contains(t, text, first)
			require.Contains(t, text, "Local clinic")
			require.Less(t, strings.Index(text, first), strings.Index(text, "Local clinic"), "priority must affect extracted PDF order")
			docx, err := svc.DOCXBytes(ctx, userID, id)
			require.NoError(t, err)
			docxLines, _, err := documents.ReadDOCX(docx)
			require.NoError(t, err)
			docxText := strings.Join(docxLines, "\n")
			require.Contains(t, docxText, first)
			require.Contains(t, docxText, "Local clinic")
			require.Less(t, strings.Index(docxText, first), strings.Index(docxText, "Local clinic"), "DOCX must follow the same saved priority as the PDF")
			report, err := svc.VerifyVersionPDF(ctx, userID, id)
			require.NoError(t, err)
			require.Empty(t, report.Issues, "verification must use the stored order, not the legacy order")

			profile.Certifications = nil
			profile.EducationDetails = nil
			report, err = svc.VerifyVersionPDF(ctx, userID, id)
			require.NoError(t, err)
			require.Empty(t, report.Issues, "live profile edits must not change verification of a saved version")
			reopenedDOCX, err := svc.DOCXBytes(ctx, userID, id)
			require.NoError(t, err)
			require.Equal(t, docx, reopenedDOCX, "DOCX reopens from the saved version, not the live profile")
		})
	}
}

func TestRealChromeBundledMarketDefaultsVerifyResumeAndCoverLetter(t *testing.T) {
	if os.Getenv("ROD_BROWSER_BIN") == "" {
		t.Skip("set ROD_BROWSER_BIN to run Chrome PDF tests")
	}

	ctx := context.Background()
	svc, _, _, _, userID := newRealIntegrationService(t)
	svc.Renderer = resume.NewPDFRenderer(svc.StylesDir)
	svc.Biller = nil
	profile := longProfile()
	profile.PersonalInformation.Name = "Ana-María Zoë"
	profile.PersonalInformation.Surname = "Müller Rivera-Santos"
	profile.Summary = "Coordinator supporting clients in Montréal, München and São Paulo."
	for i := range profile.ExperienceDetails {
		profile.ExperienceDetails[i].Company = "Harbor Services"
	}
	profile.ExperienceDetails[0].EmploymentPeriod = "2018 to 2020"
	profile.EducationDetails = []domain.EducationDetail{
		{EducationLevel: "Bachelor of Arts", FieldOfStudy: "History", Institution: "Université de Montréal", YearOfCompletion: "2017"},
		{EducationLevel: "Certificate", FieldOfStudy: "Client Services", Institution: "München Institute for Continuing Studies", YearOfCompletion: "2021"},
	}
	profile.Certifications = []domain.Certification{{Name: "Service Coordination", Issuer: "Regional Council", Date: "2022"}}
	svc.LoadProfile = func(string) (*domain.ResumeProfile, error) { return profile, nil }

	markets := map[string]string{
		"Australia":      "style_au.css",
		"France":         "style_fr.css",
		"Germany":        "style_de.css",
		"Generic":        "",
		"India":          "style_in.css",
		"Nordics":        "style_nordics.css",
		"Pakistan":       "style_pk.css",
		"United Kingdom": "style_uk.css",
		"United States":  "style_us.css",
	}
	for market, cssFile := range markets {
		t.Run(market, func(t *testing.T) {
			rc := documents.RenderContext{Language: "en", Market: market}
			versionID, err := svc.CreateResumeFromProfile(ctx, userID, market, rc)
			require.NoError(t, err)

			_, _, row, err := svc.Store.GetVersionRow(ctx, userID, versionID)
			require.NoError(t, err)
			require.Equal(t, market, row.Market)
			require.Empty(t, row.StyleName, "exercise the bundled market default")
			if cssFile == "" {
				require.Empty(t, row.CSSFilePath, "Generic uses the built-in default stylesheet")
			} else {
				require.Equal(t, cssFile, filepath.Base(row.CSSFilePath), "market CSS must be loaded")
			}

			report, err := svc.VerifyVersionPDF(ctx, userID, versionID)
			require.NoError(t, err)
			require.True(t, report.Extracted)
			require.GreaterOrEqual(t, report.Pages, 2, "long resume must paginate for %s", market)
			require.Empty(t, report.Issues, "valid %s market PDF must pass verification", market)

			pdf, _, _, err := svc.PDFBytes(ctx, userID, versionID)
			require.NoError(t, err)
			text, err := resume.TextFromReader(bytes.NewReader(pdf), "resume.pdf")
			require.NoError(t, err)
			require.Contains(t, text, "Coordinator 0")
			require.Contains(t, text, "Coordinator 13")
			require.Contains(t, text, "Müller Rivera-Santos")
			require.Contains(t, text, "Université de Montréal")
			require.Contains(t, text, "Harbor Services")
			require.Less(t, strings.Index(text, "Coordinator 0"), strings.Index(text, "Coordinator 13"),
				"PDF reading order must remain chronological for %s", market)

			docx, err := svc.DOCXBytes(ctx, userID, versionID)
			require.NoError(t, err)
			docxLines, _, err := documents.ReadDOCX(docx)
			require.NoError(t, err)
			docxText := strings.Join(docxLines, "\n")
			require.Contains(t, docxText, "Coordinator 0")
			require.Contains(t, docxText, "Coordinator 13")
			require.Contains(t, docxText, "Müller Rivera-Santos")
			require.Contains(t, docxText, "München Institute for Continuing Studies")

			coverID, err := svc.SaveCoverLetter(ctx, userID, "Cover "+market,
				"Dear Hiring Team,\n\nI am applying for the coordinator position. My experience includes scheduling and client support.\n\nKind regards,\nAna Rivera",
				rc)
			require.NoError(t, err)
			coverReport, err := svc.VerifyVersionPDF(ctx, userID, coverID)
			require.NoError(t, err)
			require.True(t, coverReport.Extracted)
			require.GreaterOrEqual(t, coverReport.Pages, 1)
			require.Empty(t, coverReport.Issues, "valid %s cover letter must pass verification", market)
		})
	}
}

func TestPDFVerificationCacheMetersReuseWithoutCharging(t *testing.T) {
	ctx := context.Background()
	svc, quotaSvc, resourceSvc, db, userID := newRealIntegrationService(t)
	svc.ServerWork = resourceSvc
	svc.Biller = nil

	before, err := quotaSvc.RowForUser(userID)
	require.NoError(t, err)
	versionID, err := svc.CreateResumeFromProfile(ctx, userID, "Cached verification", documents.RenderContext{Language: "en"})
	require.NoError(t, err)

	first, err := svc.VerifyVersionPDF(ctx, userID, versionID)
	require.NoError(t, err)
	second, err := svc.VerifyVersionPDF(ctx, userID, versionID)
	require.NoError(t, err)
	require.Equal(t, first, second)

	readiness, err := svc.Readiness(ctx, userID, versionID)
	require.NoError(t, err)
	require.True(t, readiness.Readable)

	payload, err := svc.UploadPayloadForVersion(ctx, userID, versionID)
	require.NoError(t, err)
	require.Equal(t, "application/pdf", payload.MediaType)

	var misses, hits int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM resource_usage_events
		WHERE user_id = ? AND unit = 'server_wall_ms' AND pricing_status = 'unpriced'
			AND work_category = 'pdf_verification'`, userID).Scan(&misses))
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM resource_usage_events
		WHERE user_id = ? AND unit = 'server_wall_ms' AND pricing_status = 'unpriced'
			AND work_category = 'pdf_verification_cache_hit'`, userID).Scan(&hits))
	assert.Equal(t, 1, misses, "only the first validation extracts PDF text")
	assert.Equal(t, 2, hits, "repeat verification and upload reuse the cached report")
	var readinessEvents int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM resource_usage_events
		WHERE user_id = ? AND unit = 'server_wall_ms' AND pricing_status = 'unpriced'
			AND work_category = 'document_readiness'`, userID).Scan(&readinessEvents))
	assert.Equal(t, 1, readinessEvents, "readiness meters its combined work only once")

	after, err := quotaSvc.RowForUser(userID)
	require.NoError(t, err)
	assert.Equal(t, before.TrialRemainingCredits, after.TrialRemainingCredits, "local validation never burns credits")
}

func TestSavedCareerChangeOrderSurvivesTailoredSkillRemoval(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, uid := newRealIntegrationService(t)
	svc.Biller = nil
	p := longProfile()
	p.Skills = []string{"Analytics"}
	p.ExperienceDetails = []domain.ExperienceDetail{{Position: "Nurse", Company: "Local clinic"}}
	p.GeneratedSectionPriority = resume.GuidanceFor(p, "Analytics specialist").SectionPriority()
	p.Skills = nil
	id, err := svc.SaveResumeVersion(ctx, uid, "", "Career change", documents.SourceJobTailored, p, documents.RenderContext{Language: "en"})
	require.NoError(t, err)
	_, _, row, err := svc.Store.GetVersionRow(ctx, uid, id)
	require.NoError(t, err)
	snap, err := documents.ParseRenderSnapshot(row.RenderSnapshotJSON)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(snap.SectionOrder), 5)
	require.Equal(t, []string{"summary", "skills", "certifications", "education", "experience"}, snap.SectionOrder[:5])
}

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
	docxText := strings.Join(lines, "\n")
	require.Contains(t, docxText, "Coordinator 0 | Harbor Ltd 0 | Sydney, Australia | Jan 2000 to Dec 2000")
	require.Contains(t, docxText, "Coordinator 13 | Harbor Ltd 13 | Sydney, Australia | Jan 2013 to Dec 2013")
	require.Contains(t, docxText, "City University")
	require.Contains(t, docxText, "Scheduling")
	assert.Less(t, strings.Index(docxText, "Coordinator 13 |"), strings.Index(docxText, "Scheduling"), "saved senior-profile priority applies to DOCX too")

	var n int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM resource_usage_events WHERE user_id = ? AND unit = 'server_wall_ms' AND pricing_status = 'unpriced' AND work_category = 'document_section_planning'`, userID).Scan(&n))
	assert.Equal(t, 1, n, "section planning is measured independently of paid rendering")
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM resource_usage_events WHERE user_id = ? AND unit = 'server_wall_ms' AND pricing_status = 'unpriced' AND work_category IN ('pdf_verification','docx_export')`, userID).Scan(&n))
	assert.Equal(t, 2, n, "local work is metered even though it is never charged")
	after, err := quotaSvc.RowForUser(userID)
	require.NoError(t, err)
	assert.Equal(t, before.TrialRemainingCredits, after.TrialRemainingCredits, "local work burns no credits")
}

func TestRealChromeCoverLetterPDFVerifies(t *testing.T) {
	if os.Getenv("ROD_BROWSER_BIN") == "" {
		t.Skip("set ROD_BROWSER_BIN to run Chrome PDF tests")
	}
	ctx := context.Background()
	svc, _, _, _, userID := newRealIntegrationService(t)
	svc.Renderer = resume.NewPDFRenderer(svc.StylesDir)
	body := "Dear Hiring Team,\n\nI am applying for the coordinator position.\n\nMy recent work covered scheduling and client support.\n\nKind regards,\nAna Rivera"
	versionID, err := svc.SaveCoverLetter(ctx, userID, "Cover", body, documents.RenderContext{Language: "en"})
	require.NoError(t, err)

	rep, err := svc.VerifyVersionPDF(ctx, userID, versionID)
	require.NoError(t, err)
	assert.Empty(t, rep.Issues, "%+v", rep.Issues)
	assert.True(t, rep.Extracted)
	assert.GreaterOrEqual(t, rep.Pages, 1)
}

type brokenRenderer struct{ countingRenderer }

func (*brokenRenderer) RenderResume(context.Context, *domain.ResumeProfile, string, string, *resume.RenderOptions) ([]byte, error) {
	return []byte("%PDF-truncated"), nil
}

func TestUploadPayloadRejectsUnreadablePDF(t *testing.T) {
	ctx := context.Background()
	svc, _, userID := newTestService(t, &brokenRenderer{})
	versionID, err := svc.CreateResumeFromProfile(ctx, userID, "Broken", documents.RenderContext{Language: "en"})
	require.NoError(t, err)
	_, err = svc.UploadPayloadForVersion(ctx, userID, versionID)
	require.ErrorContains(t, err, "failed verification")

	good, _, goodUser := newTestService(t, &countingRenderer{})
	goodID, err := good.CreateResumeFromProfile(ctx, goodUser, "Good", documents.RenderContext{Language: "en"})
	require.NoError(t, err)
	payload, err := good.UploadPayloadForVersion(ctx, goodUser, goodID)
	require.NoError(t, err)
	assert.Equal(t, "application/pdf", payload.MediaType)
}

// Strict upload verification must never reject a valid Chrome-rendered document.
func TestRealChromeUploadPayloadAcceptsValidDocuments(t *testing.T) {
	if os.Getenv("ROD_BROWSER_BIN") == "" {
		t.Skip("set ROD_BROWSER_BIN to run Chrome PDF tests")
	}
	ctx := context.Background()
	svc, _, _, _, userID := newRealIntegrationService(t)
	svc.Renderer = resume.NewPDFRenderer(svc.StylesDir)
	profiles := map[string]*domain.ResumeProfile{
		"long":   longProfile(),
		"sparse": {PersonalInformation: domain.PersonalInformation{Name: "Li", Surname: "Wei"}},
		"unicode": {
			PersonalInformation: domain.PersonalInformation{Name: "Zoë", Surname: "Müller-Łukasiewicz", Email: "zoe@example.com"},
			Summary:             "日本語の説明 — registered nurse & educator <10 years>",
			ExperienceDetails:   []domain.ExperienceDetail{{Position: "Nurse", Company: "Hôpital", KeyResponsibilities: []string{"Soins aux patients (adultes)"}}},
		},
	}
	for name, p := range profiles {
		svc.LoadProfile = func(string) (*domain.ResumeProfile, error) { return p, nil }
		id, err := svc.CreateResumeFromProfile(ctx, userID, name, documents.RenderContext{Language: "en"})
		require.NoError(t, err, name)
		payload, err := svc.UploadPayloadForVersion(ctx, userID, id)
		require.NoError(t, err, name)
		assert.Equal(t, "application/pdf", payload.MediaType, name)
	}
	id, err := svc.SaveCoverLetter(ctx, userID, "Cover", "Dear team,\n\nThank you.", documents.RenderContext{Language: "en"})
	require.NoError(t, err)
	_, err = svc.UploadPayloadForVersion(ctx, userID, id)
	require.NoError(t, err)
}
