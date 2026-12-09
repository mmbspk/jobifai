package applicationanswers_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/domain"
)

func TestReviewJobContextIsOwnedAndDoesNotDuplicateReviews(t *testing.T) {
	svc, _, database := setup(t)
	ctx := t.Context()
	_, err := database.Exec(`INSERT INTO apply_attempts(id,user_id,platform,job_id,url,role,company) VALUES('own','candidate','linkedin','123','https://ats.example/application/123','Engineer','Example'),('foreign','other','linkedin','456','https://private.example/job','Private role','Private employer')`)
	require.NoError(t, err)
	_, err = database.Exec(`INSERT INTO jobs_applied(id,user_id,platform,role,company,link) VALUES('123','candidate','linkedin','Engineer','Example','https://www.linkedin.com/jobs/view/123/'),('456','other','linkedin','Private role','Private employer','https://private.example/job')`)
	require.NoError(t, err)
	_, err = database.Exec(`INSERT INTO jobs_pending_review(job_id,user_id,platform,role,company,link) VALUES('123','candidate','linkedin','Engineer','Example','https://www.linkedin.com/jobs/view/123/')`)
	require.NoError(t, err)
	for _, tc := range []struct{ job, attempt string }{{"123", "own"}, {"456", "foreign"}, {"123", ""}} {
		id, err := svc.RecordEncounter(ctx, "candidate", domain.ApplicationAnswerEncounter{ID: tc.job + tc.attempt, FieldSignature: tc.job + tc.attempt, Question: "Experience?", Status: "required", ProfileRevision: "observed", JobID: tc.job, AttemptID: tc.attempt})
		require.NoError(t, err)
		review, err := svc.GetReview(ctx, "candidate", id)
		require.NoError(t, err)
		if tc.job == "123" {
			require.Equal(t, "https://www.linkedin.com/jobs/view/123/", review.JobURL)
			require.Equal(t, "Engineer", review.JobTitle)
			require.Equal(t, "Example", review.JobCompany)
		} else {
			require.Empty(t, review.JobURL)
			require.Empty(t, review.JobTitle)
			require.Empty(t, review.JobCompany)
		}
	}
	page, err := svc.ListReviews(ctx, "candidate", "", "active", 20)
	require.NoError(t, err)
	require.Len(t, page.Items, 3)
}

func TestProfileBackedEncounterNeedsCurrentFactsAndCreatesNoConfirmation(t *testing.T) {
	svc, cfg, _ := setup(t)
	ctx := t.Context()
	profile := domain.ResumeProfile{Summary: "I build APIs."}
	require.NoError(t, cfg.Set("candidate", "resume_profile", profile))
	e := domain.ApplicationAnswerEncounter{ID: "verified", FieldSignature: "api", Question: "Have you built APIs?", Status: "suggested", Source: "profile_information", ProposedAnswer: "Yes", Evidence: []string{"I build APIs."}, ProfileRevision: applicationanswers.ProfileRevision(&profile)}
	id, err := svc.RecordEncounter(ctx, "candidate", e)
	require.NoError(t, err)
	require.NoError(t, svc.MarkFilled(ctx, "candidate", e.ID, "Yes"))
	active, err := svc.ListReviews(ctx, "candidate", "", "active", 20)
	require.NoError(t, err)
	require.Zero(t, active.UnresolvedCount)
	require.Zero(t, active.UnreadCount)
	review, err := svc.GetReview(ctx, "candidate", id)
	require.NoError(t, err)
	require.Equal(t, "resolved", review.Lifecycle)
	require.Equal(t, "Yes", review.AnswerUsed)
	require.Nil(t, review.Confirmation)
	require.Empty(t, review.ConfirmedAnswer)
	e.ID = "stale"
	profile.Summary = "Changed facts"
	require.NoError(t, cfg.Set("candidate", "resume_profile", profile))
	_, err = svc.RecordEncounter(ctx, "candidate", e)
	require.ErrorIs(t, err, applicationanswers.ErrConflict)
	e.ID = "no-evidence"
	e.ProfileRevision = applicationanswers.ProfileRevision(&profile)
	e.Evidence = nil
	_, err = svc.RecordEncounter(ctx, "candidate", e)
	require.ErrorIs(t, err, applicationanswers.ErrInvalidInput)
}

func TestProfileBackedEncounterRejectsRequiredStatusWithoutWriting(t *testing.T) {
	svc, cfg, database := setup(t)
	p := domain.ResumeProfile{Summary: "I build APIs."}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	e := domain.ApplicationAnswerEncounter{ID: "required-profile", FieldSignature: "api", Question: "Have you built APIs?", Status: "required", Source: "profile_information", ProposedAnswer: "Yes", Evidence: []string{"I build APIs."}, ProfileRevision: applicationanswers.ProfileRevision(&p)}
	_, err := svc.RecordEncounter(t.Context(), "candidate", e)
	require.ErrorIs(t, err, applicationanswers.ErrInvalidInput)
	for _, table := range []string{"application_answer_reviews", "application_answer_encounters", "confirmed_application_answers"} {
		var count int
		require.NoError(t, database.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE user_id='candidate'").Scan(&count))
		require.Zero(t, count, table)
	}
}
