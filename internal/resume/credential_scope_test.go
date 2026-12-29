package resume

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestProfessionalCredentialScope(t *testing.T) {
	for _, tc := range []struct{ claim, record, alias string }{
		{"I am an RN specializing in pediatrics.", "Registered Nurse License", "RN"},
		{"I am a registered nurse.", "Nursing Registration", "RN licence"},
		{"I hold a CPA.", "Certified Public Accountant", "CPA"},
		{"I am a licensed electrician with field experience.", "Electrician licence", "Electrician license"},
		{"I'm a registered teacher.", "Teacher Registration", "Registered Teacher"},
		{"I hold a PMP certification.", "Project Management Professional (PMP)", "PMP"},
		{"I am certified in First Aid and assist visitors.", "First Aid", "First Aid Certificate"},
		{"I am a chartered surveyor.", "Chartered Surveyor", "Chartered Surveyor"},
		{"I hold a CISSP.", "Certified Information Systems Security Professional", "CISSP"},
	} {
		t.Run(tc.record, func(t *testing.T) {
			check := func(ok bool, cs ...domain.Certification) {
				t.Helper()
				p := &domain.ResumeProfile{Certifications: cs, Skills: []string{tc.record}}
				g := p.Clone()
				g.Summary = tc.claim
				for _, fs := range [][]Finding{ClaimFindings(p, &g, tc.claim), LetterFindings(p, tc.claim, tc.claim)} {
					if ok {
						require.NoError(t, BlockingError(fs))
					} else {
						require.Contains(t, codes(fs, SeverityBlocking), "unsupported_credential")
					}
				}
			}
			check(false)
			current := domain.Certification{Name: tc.record, Date: "current"}
			check(true, current)
			for _, status := range []string{"revoked", "expired", "suspended", "inactive"} {
				bad := domain.Certification{Name: tc.alias, Date: status}
				check(false, bad)
				check(false, current, bad)
				check(false, bad, current)
			}
		})
	}
}

func TestCompoundCredentialNames(t *testing.T) {
	p := domain.ResumeProfile{Certifications: []domain.Certification{{Name: "Health and Safety"}, {Name: "First Aid"}}}
	require.NoError(t, BlockingError(LetterFindings(&p, "I am certified in Health and Safety.", "")))
	require.Error(t, BlockingError(LetterFindings(&p, "I am certified in First Aid and CPR.", "")))
}

func TestAliasConflictAcrossScoringAndLetters(t *testing.T) {
	p := domain.ResumeProfile{Certifications: []domain.Certification{{Name: "CPA"}, {Name: "Certified Public Accountant", Date: "revoked"}}}
	m := matchRequirements(p, "Required credential: CPA")
	require.Len(t, m, 1)
	require.Equal(t, "unknown", m[0].Status)
	require.Error(t, BlockingError(LetterFindings(&p, "I am a certified public accountant.", "")))
	p.Certifications = p.Certifications[:1]
	require.NoError(t, BlockingError(LetterFindings(&p, "I am a certified public accountant.", "")))
	require.Error(t, BlockingError(LetterFindings(&p, "I am a certified public accountant and I am a licensed electrician.", "")))
}

func TestCredentialContextBoundaries(t *testing.T) {
	p := &domain.ResumeProfile{EducationDetails: []domain.EducationDetail{{EducationLevel: "MBA", FieldOfStudy: "Nursing"}}}
	for _, s := range []string{"I hold an MBA.", "I plan to become a registered teacher.", "My RN supervisor trained me.", "I am registered for training.", "I work with a licensed electrician.", "I am a software engineer."} {
		require.NoError(t, BlockingError(LetterFindings(p, s, "")), s)
	}
	require.Error(t, BlockingError(LetterFindings(p, "I am a registered nurse.", "")))
}
