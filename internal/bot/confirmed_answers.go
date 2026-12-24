package bot

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/user/jobifai/internal/domain"
)

// Runtime confirmations are loaded by the server. The ordinary ResumeProfile
// JSON/YAML decoder cannot populate this sidecar or forge an attestation.
func marshalGroundedProfile(p *domain.ResumeProfile) ([]byte, error) {
	if p == nil {
		return json.Marshal(p)
	}
	confirmed := append([]domain.ConfirmedApplicationAnswer(nil), p.ConfirmedAnswers...)
	for i := range confirmed {
		if confirmed[i].Meaning.PolicyVersion != 0 {
			// Retain revision identity for invalidation, never offer standing rules as model evidence.
			a := confirmed[i]
			confirmed[i] = domain.ConfirmedApplicationAnswer{ID: a.ID, Revision: a.Revision, Status: a.Status}
			continue
		}
		if len(confirmed[i].Scope.ExactJobs) > 0 {
			// Preserve evidence indices without exposing literal decisions to the model.
			confirmed[i] = domain.ConfirmedApplicationAnswer{}
			continue
		}
		o := &confirmed[i].Original
		o.FieldSignature = ""
		o.JobTitle = ""
		o.ReviewRevision = 0
		if o.Field != nil {
			field := *o.Field
			field.OptionValues = nil
			o.Field = &field
		}
		if o.ContextKey != "" {
			var qualifiers map[string]any
			if json.Unmarshal([]byte(o.ContextKey), &qualifiers) == nil {
				delete(qualifiers, "Values")
				delete(qualifiers, "OptionsHash")
				raw, _ := json.Marshal(qualifiers)
				o.ContextKey = string(raw)
			} else {
				o.ContextKey = ""
			}
		}
	}
	return json.Marshal(struct {
		*domain.ResumeProfile
		Confirmed []domain.ConfirmedApplicationAnswer `json:"confirmed_answers,omitempty"`
	}{p, confirmed})
}

func answerEvidenceDigest(p *domain.ResumeProfile) string {
	if p == nil {
		return ""
	}
	raw, err := marshalGroundedProfile(p)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (m *Manager) enrichConfirmedProfile(userID string, p *domain.ResumeProfile) *domain.ResumeProfile {
	if p == nil {
		return nil
	}
	loader, ok := m.applicationAnswers.(interface {
		LoadConfirmedAnswers(context.Context, string) ([]domain.ConfirmedApplicationAnswer, error)
	})
	if !ok {
		return p
	}
	ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
	defer cancel()
	answers, err := loader.LoadConfirmedAnswers(ctx, userID)
	if err != nil {
		return nil
	} // fail closed, never substitute stale declarations
	copy := *p
	copy.ConfirmedAnswers = answers
	return &copy
}

func confirmedEvidenceIndex(path string) (int, bool) {
	if !strings.HasPrefix(path, "/confirmed_answers/") {
		return 0, false
	}
	parts := strings.Split(strings.TrimPrefix(path, "/confirmed_answers/"), "/")
	if len(parts) < 3 {
		return 0, false
	}
	index, err := strconv.Atoi(parts[0])
	return index, err == nil && index >= 0
}

func confirmedScopeCompatible(p *domain.ResumeProfile, snap StepSnapshot, f SnapField, evidence []ProfileEvidence) bool {
	if p == nil {
		return false
	}
	referenced := map[int]bool{}
	statements := map[int]bool{}
	for _, e := range evidence {
		if !strings.HasPrefix(e.Path, "/confirmed_answers/") {
			continue
		}
		i, ok := confirmedEvidenceIndex(e.Path)
		if !ok || i >= len(p.ConfirmedAnswers) {
			return false
		}
		referenced[i] = true
		if e.Path == fmt.Sprintf("/confirmed_answers/%d/meaning/statement", i) {
			statements[i] = true
		}
	}
	for i := range referenced {
		a := p.ConfirmedAnswers[i]
		if a.Meaning.PolicyVersion != 0 || !statements[i] || a.Status != "active" || strings.TrimSpace(a.Meaning.Statement) == "" {
			return false
		}
		if a.Meaning.ValidUntil != "" {
			until, err := time.Parse("2006-01-02", a.Meaning.ValidUntil)
			if err != nil || !time.Now().UTC().Before(until.Add(24*time.Hour)) {
				return false
			}
		}
		if a.Scope.Country != "" && !questionCountryMatches(f, a.Scope.Country) {
			return false
		}
		switch a.Scope.Level {
		case "equivalent":
		case "employer":
			if a.Scope.Employer == "" || !strings.EqualFold(a.Scope.Employer, snap.EmployerKey) {
				return false
			}
		case "question":
			if a.Scope.Platform != snap.Platform || !strings.EqualFold(a.Scope.Employer, snap.EmployerKey) || a.Scope.JobID != "" && a.Scope.JobID != f.JobID {
				return false
			}
			if normalizeLabel(a.Original.Question) != normalizeLabel(f.Label) {
				return false
			}
			if a.Original.Field != nil && (normalizeLabel(a.Original.Field.Group) != normalizeLabel(f.Group) || normalizeLabel(a.Original.Field.HelpText) != normalizeLabel(f.HelpText)) {
				return false
			}
			if a.Scope.JobID == "" && a.Original.FieldSignature != f.FieldSignature(snap.Platform) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Permission applies only to explicitly named hiring-verification methods.
// Unknown terms, unrelated sensitive declarations and history/eligibility
// questions cannot inherit a verification preference.
func requestedVerificationMethods(f SnapField) ([]string, bool) {
	text := strings.ToLower(f.Label + " " + f.Group + " " + f.HelpText + " " + strings.Join(f.Options, " "))
	if !matchesAny(text, "consent", "permission", "authorize", "authorise", "willing", "agree to", "refuse", "decline", "permit", "allow") || matchesAny(text, "terms and conditions", "terms of service", "privacy policy", "disability", "veteran", "ethnicity", "i certify", "attest", "convicted", "do you have", "have you ever", "drug", "credit check", "medical", "marketing", "data sale") {
		return nil, false
	}
	methods := []string{}
	if matchesAny(text, "government-issued", "government issued", "identity document", "official id", "government id", "photo id", "passport", "driver's license", "driver’s licence") {
		methods = append(methods, "identity_document")
	}
	if matchesAny(text, "facial", "biometric", "selfie") {
		methods = append(methods, "facial_biometrics")
	}
	if matchesAny(text, "background check", "background screening", "criminal record check", "police check") {
		methods = append(methods, "background_check")
	}
	if matchesAny(text, "reference check", "contact your referees", "contact my referees") {
		methods = append(methods, "reference_check")
	}
	return methods, len(methods) > 0
}

func confirmedDeclarationCompatible(p *domain.ResumeProfile, snap StepSnapshot, f SnapField, evidence []ProfileEvidence) bool {
	if !manualDeclaration(f) {
		return true
	}
	if f.Type == SnapTypeCheckbox && len(f.Options) > 1 {
		return false
	}
	requested, ok := requestedVerificationMethods(f)
	if !ok || !confirmedScopeCompatible(p, snap, f, evidence) {
		return false
	}
	for _, e := range evidence {
		i, ok := confirmedEvidenceIndex(e.Path)
		if !ok || i >= len(p.ConfirmedAnswers) {
			continue
		}
		a := p.ConfirmedAnswers[i]
		if e.Path != fmt.Sprintf("/confirmed_answers/%d/meaning/statement", i) || a.Meaning.Kind != "verification_consent" || (a.Meaning.Decision != "allow" && a.Meaning.Decision != "decline") {
			continue
		}
		covered := true
		for _, method := range requested {
			if !containsExact(a.Meaning.Methods, method) {
				covered = false
			}
		}
		// A refusal of a combination cannot establish individual refusals.
		if a.Meaning.Decision == "decline" && len(a.Meaning.Methods) != len(requested) {
			covered = false
		}
		if covered {
			return true
		}
	}
	return false
}

func containsExact(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func hasConfirmedDeclaration(p *domain.ResumeProfile, snap StepSnapshot, f SnapField) bool {
	if p == nil {
		return false
	}
	for i, a := range p.ConfirmedAnswers {
		e := []ProfileEvidence{{Path: fmt.Sprintf("/confirmed_answers/%d/meaning/statement", i), Quote: a.Meaning.Statement}}
		if confirmedDeclarationCompatible(p, snap, f, e) {
			return true
		}
	}
	return false
}

func semanticSensitiveEvidenceCompatible(p *domain.ResumeProfile, snap StepSnapshot, f SnapField, value string, evidence []ProfileEvidence) bool {
	if manualDeclaration(f) {
		return confirmedDeclarationCompatible(p, snap, f, evidence)
	}
	return sensitiveEvidenceCompatible(f, value, evidence)
}

func exactConfirmationAllows(p *domain.ResumeProfile, snap StepSnapshot, f SnapField, value string) bool {
	if p == nil {
		return false
	}
	for i, a := range p.ConfirmedAnswers {
		if a.Meaning.PolicyVersion != 0 || a.Original.FieldSignature != f.FieldSignature(snap.Platform) || a.Original.Answer != value {
			continue
		}
		if manualDeclaration(f) && a.Scope.Level != "question" {
			continue
		} // broader permission needs semantic verification
		e := []ProfileEvidence{{Path: fmt.Sprintf("/confirmed_answers/%d/meaning/statement", i), Quote: a.Meaning.Statement}}
		if confirmedScopeCompatible(p, snap, f, e) {
			return true
		}
	}
	return false
}

func confirmedResolutionUsed(p *domain.ResumeProfile, snap StepSnapshot, f SnapField, r FieldResolution) bool {
	if r.Pending || r.Action != ActionFill {
		return false
	}
	if r.Source == SourceMapping && r.Provenance == ProvenanceConfirmedByReviewer {
		if r.confirmedID != "" {
			return true
		}
		return exactConfirmationAllows(p, snap, f, r.Value)
	}
	if r.Provenance != ProvenanceVerifiedByModel {
		return false
	}
	var evidence []ProfileEvidence
	valid := false
	if r.grounded != nil {
		evidence = r.grounded.evidence
		valid = validGroundedProof(r.grounded, p, snap, f, r.IntentType, r.BindingKey, r.Value)
	} else if r.cached != nil {
		evidence = r.cached.Evidence
		valid = reusableGroundedCache(r.cached, p, snap, f, r)
	}
	if !valid {
		return false
	}
	for _, e := range evidence {
		if _, ok := confirmedEvidenceIndex(e.Path); ok {
			return true
		}
	}
	return false
}

func permissionMethod(f SnapField) string {
	return domain.PermissionMethod(f.Label, &domain.ApplicationAnswerField{Version: 1, Type: string(f.Type), Options: f.Options, Group: f.Group, HelpText: f.HelpText, Truncated: f.Truncated})
}

// verifiedApplicationHeading requires scanner provenance as well as a title
// matching this board and employer. Text alone cannot identify a page title.
func verifiedApplicationHeading(snap StepSnapshot, f SnapField) bool {
	b := f.BrowserField
	return b != nil && b.Recovered == nil && b.ApplicationHeading == snap.Platform &&
		normalizeLabel(b.Group) == f.Group && applicationTitle(snap.Platform, snap.EmployerKey, f.Group)
}

func applicationTitle(platform, employer, group string) bool {
	switch domain.Platform(platform) {
	case domain.PlatformLinkedIn:
		employer = normalizeLabel(employer)
		return employer != "" && strings.EqualFold(group, "Apply to "+employer)
	case domain.PlatformSeek:
		return group == "Your details"
	}
	return false
}

func permissionContext(snap StepSnapshot, f SnapField) SnapField {
	if !verifiedApplicationHeading(snap, f) {
		return f
	}
	candidate := f
	candidate.Group = ""
	if permissionMethod(candidate) == "" {
		return f
	}
	return candidate
}

// New instructions never enter the model path, even as fallback evidence.
func standingPermission(p *domain.ResumeProfile, snap StepSnapshot, f SnapField) (FieldResolution, bool) {
	if p == nil {
		return FieldResolution{}, false
	}
	active := false
	for _, a := range p.ConfirmedAnswers {
		if a.Meaning.PolicyVersion != 0 {
			active = true
			break
		}
	}
	if !active {
		return FieldResolution{}, false
	}
	method := permissionMethod(permissionContext(snap, f))
	if method == "" && !manualDeclaration(f) {
		return FieldResolution{}, false
	}
	// Preserve independent legacy approvals for unrelated methods.
	methods, _ := requestedVerificationMethods(f)
	related := false
	for _, a := range p.ConfirmedAnswers {
		if a.Meaning.PolicyVersion == 0 {
			continue
		}
		for _, m := range a.Meaning.Methods {
			if m == method || containsExact(methods, m) || m == domain.PrivacyMethod && policyAgreement(f) {
				related = true
			}
		}
	}
	if !related {
		return FieldResolution{}, false
	}
	// An explicit answer for exactly this application may override a default.
	if prior, ok := priorExactConfirmation(p, snap, f); ok {
		for i := range p.ConfirmedAnswers {
			a := &p.ConfirmedAnswers[i]
			if prior.confirmedID == a.ID && exactJobControl(a, snap, f) {
				return prior, true
			}
		}
	}
	e := reviewEncounterIdentity(nil, snap, f, p, false)
	d := domain.ResolvePermission(domain.PermissionTarget{Method: method, PrivacyTerms: f.HelpText, Employer: snap.EmployerKey, Country: e.Country, Platform: snap.Platform, JobID: f.JobID, Signature: e.FieldSignature}, p.ConfirmedAnswers, time.Now())
	if f.ValidationErr != "" || !accessibleIdentityAgrees(f) || f.Truncated {
		d.Decision = "ask"
		d.Reason = "control needs review"
	}
	if d.Decision == "ask" {
		return FieldResolution{Ref: f.Ref, Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingNeedsPermission, permission: &d}, true
	}
	return FieldResolution{Ref: f.Ref, Source: SourceMapping, Action: ActionFill, Value: map[string]string{"allow": "Yes", "decline": "No"}[d.Decision], Provenance: ProvenanceConfirmedByReviewer, confirmedID: d.EvidenceID, permission: &d}, true
}
