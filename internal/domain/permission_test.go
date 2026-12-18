package domain

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPermissionScopeAndExceptions(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	q := "Do you consent to a background check?"
	base := ConfirmedApplicationAnswer{ID: "global", Revision: 2, Status: "active", Scope: AnswerReuseScope{Level: "equivalent"}, Original: ConfirmedAnswerOriginal{Employer: "Acme", Question: q, Answer: "Yes", Field: &ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}}}, Meaning: AnswerMeaning{PolicyVersion: 1, Kind: "verification_consent", Methods: []string{"background_check"}, Decision: "allow", Statement: "Question: " + q + "\nConfirmed answer: Yes"}}
	target := PermissionTarget{Method: "background_check", Employer: "Other", Country: "AU"}
	decide := func(records ...ConfirmedApplicationAnswer) PermissionDecision {
		return ResolvePermission(target, records, now)
	}
	d := decide(base)
	require.Equal(t, "allow", d.Decision)
	require.Equal(t, "global", d.EvidenceID)
	require.Equal(t, 1, d.Version)
	for _, method := range []string{"credit_check", "facial_biometrics", "marketing", "current_employer", "reference_check", PrivacyMethod, ""} {
		changed := target
		changed.Method = method
		require.Equal(t, "ask", ResolvePermission(changed, []ConfirmedApplicationAnswer{base}, now).Decision)
	}
	deny := base
	deny.ID = "override"
	deny.Original.Answer = "No"
	deny.Meaning.Decision = "decline"
	deny.Meaning.Statement = "Question: " + q + "\nConfirmed answer: No"
	require.Equal(t, "ask", decide(base, deny).Decision)
	require.Equal(t, "ask", decide(deny, base).Decision)
	deny.Scope = AnswerReuseScope{Level: "employer", Employer: "Other"}
	deny.Original.Employer = "Other"
	require.Equal(t, "decline", decide(deny, base).Decision)
	require.Equal(t, "decline", decide(base, deny).Decision)
	deny.Scope.Country = "NZ"
	deny.Original.Country = "NZ"
	require.Equal(t, "allow", decide(base, deny).Decision)
	require.Equal(t, "ask", decide(deny).Decision)
	target.Country = ""
	require.Equal(t, "ask", decide(base, deny).Decision)
	target.Country = "NZ"
	require.Equal(t, "decline", decide(base, deny).Decision)
	deny.Meaning.ValidUntil = "2026-12-16"
	require.Equal(t, "allow", decide(base, deny).Decision)
	deny.Meaning.ValidUntil = ""
	deny.Meaning.Methods = []string{"background_check", "reference_check"}
	require.Equal(t, "ask", decide(deny).Decision)
	base.Meaning.PolicyVersion = 0
	require.Equal(t, "ask", decide(base).Decision)
}

func TestPermissionWordingAndTerms(t *testing.T) {
	f := &ApplicationAnswerField{Version: 1, Type: "select", Options: []string{"No", "Yes"}}
	for _, q := range []string{"Do you refuse a background check?", "Do you consent to a background check and credit check?", "Do you consent to contacting your current employer?", "Do you agree to our privacy policy?", "I have reviewed the privacy policy"} {
		require.Empty(t, PermissionMethod(q, f))
	}
	f.HelpText = RecruitmentTerms
	require.Equal(t, PrivacyMethod, PermissionMethod("Do you agree to our privacy policy?", f))
	for _, extra := range []string{" We may share it with affiliates.", " Marketing consent.", " We retain records indefinitely."} {
		f.HelpText = RecruitmentTerms + extra
		require.Empty(t, PermissionMethod("Do you agree to our privacy policy?", f))
		require.Empty(t, PermissionMethod("Do you consent to a background check?", f))
	}
}

func TestWorldwideOptInAndReviewedPrivacyWording(t *testing.T) {
	for _, method := range []string{"biometric verification", "a government-issued id check"} {
		o := ConfirmedAnswerOriginal{Employer: "Example", Question: "Do you consent to " + method + "?", Answer: "Yes", Field: &ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}}}
		m := AnswerMeaning{Kind: "verification_consent", PolicyVersion: 1, Statement: "Question: " + o.Question + "\nConfirmed answer: Yes", Methods: []string{PermissionMethod(o.Question, o.Field)}, Decision: "allow"}
		require.True(t, ValidPermission(m, "equivalent", o))
		m.Worldwide = true
		require.False(t, ValidPermission(m, "equivalent", o))
	}
	for _, tc := range []struct{ q, terms, method string }{
		{"Do you agree to an employment reference check?", "", "reference_check"},
		{"Do you consent to a pre-employment background check?", "", "background_check"},
		{"Do you accept our privacy policy?", RecruitmentTermsAlternative, PrivacyMethod},
		{"Do you agree to the recruitment privacy policy?", RecruitmentTerms, PrivacyMethod},
	} {
		f := &ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}, HelpText: tc.terms}
		require.Equal(t, tc.method, PermissionMethod(tc.q, f))
		require.Empty(t, PermissionMethod(tc.q+" and marketing", f))
		m := AnswerMeaning{Kind: "verification_consent", PolicyVersion: 1, Statement: "Question: " + tc.q + "\nConfirmed answer: Yes", Methods: []string{tc.method}, Decision: "allow"}
		if tc.method == PrivacyMethod {
			m.Kind = "privacy_consent"
		}
		a := ConfirmedApplicationAnswer{ID: "id", Status: "active", Meaning: m, Scope: AnswerReuseScope{Level: "equivalent", Country: "DE"}, Original: ConfirmedAnswerOriginal{Country: "DE", Employer: "Example", Question: tc.q, Answer: "Yes", Field: f}}
		target := PermissionTarget{Country: "AT", Employer: "Other", Method: tc.method, PrivacyTerms: tc.terms}
		decide := func() string { return ResolvePermission(target, []ConfirmedApplicationAnswer{a}, time.Now()).Decision }
		require.Equal(t, "ask", decide())
		a.Scope.Country = ""
		require.Equal(t, "ask", decide(), "stripping a restriction must not grant authority")
		a.Meaning.Worldwide = true
		require.Equal(t, "allow", decide())
		if tc.method == PrivacyMethod {
			for _, terms := range []string{"", RecruitmentTerms, RecruitmentTermsAlternative, tc.terms + " Also marketing."} {
				if terms == tc.terms {
					continue
				}
				target.PrivacyTerms = terms
				require.Equal(t, "ask", decide())
			}
		}
	}
}
