package bot

import (
	"context"
	"strings"
	"time"

	"github.com/user/jobifai/internal/domain"
)

// listingAlias is another identity of the vacancy being applied to: the
// listing key and job ID an earlier attempt at the same listing used. Retrying
// from a URL creates a new job ID, so the listing key changes while the
// employer, the vacancy and the question stay the same.
type listingAlias struct {
	EmployerKey string
	JobID       string
	JobContext  string
}

// canonicalListingID is the job site's own listing number, read from the
// listing URL. It is stable across attempts; "" when the URL has none.
func canonicalListingID(platform, rawURL string) string {
	switch platform {
	case "linkedin":
		id := linkedInExpectedID(rawURL)
		if id != "" && strings.Trim(id, "0123456789") == "" {
			return id
		}
	case "seek":
		return seekJobIDFromURL(rawURL)
	}
	return ""
}

const maxListingAliasAttempts = 200

// sameListingAliases returns the identities earlier attempts used for this
// same listing (same site and same listing number). Only the candidate's own
// attempts are read. A display name alone never makes two listings the same.
func (b *Bot) sameListingAliases(ctx context.Context, platform string, job linkedInJob, current string) []listingAlias {
	listing := canonicalListingID(platform, job.URL)
	if listing == "" {
		return nil
	}
	seen := map[string]bool{current: true}
	var out []listingAlias
	add := func(jobID, url string) {
		key := platform + ":listing:" + jobID
		if jobID == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, listingAlias{EmployerKey: key, JobID: jobID, JobContext: jobContextFor(linkedInJob{ID: jobID, URL: url, Title: job.Title, Location: job.Location})})
	}
	add(listing, job.URL)
	add(job.ID, job.URL)
	if b == nil || b.cfg.DB == nil || b.cfg.UserID == "" {
		return out
	}
	rows, err := b.cfg.DB.QueryContext(ctx, `SELECT job_id,url FROM apply_attempts WHERE user_id=? AND platform=? AND job_id<>'' AND url<>'' ORDER BY started_at DESC LIMIT ?`, b.cfg.UserID, platform, maxListingAliasAttempts)
	if err != nil {
		b.log.Debug().Err(err).Msg("application answers: earlier attempts unavailable")
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var jobID, url string
		if rows.Scan(&jobID, &url) != nil {
			return out
		}
		if canonicalListingID(platform, url) == listing {
			add(jobID, url)
		}
	}
	return out
}

// priorExactConfirmation reuses a decision the candidate confirmed for this
// exact question at this same vacancy, after the listing key changed between
// attempts. Everything must match: site, the employer or listing identity,
// the vacancy for job-dependent questions, the exact wording (which carries
// any terms, purpose and method), group, help text, control type and the set
// of choices. This is how a confirmed permission is found again on a retry. It
// never reaches another employer, another vacancy or changed wording, and
// two different confirmed answers make it decline.
func priorExactConfirmation(p *domain.ResumeProfile, snap StepSnapshot, f SnapField) (FieldResolution, bool) {
	if p == nil || snap.EmployerKey == "" || f.Truncated {
		return FieldResolution{}, false
	}
	employers := map[string]bool{strings.ToLower(snap.EmployerKey): true}
	jobs := map[string]bool{}
	if f.JobID != "" {
		jobs[f.JobID] = true
	}
	for _, alias := range snap.listingAliases {
		employers[strings.ToLower(alias.EmployerKey)] = true
		jobs[alias.JobID] = true
	}
	var chosen *domain.ConfirmedApplicationAnswer
	value := ""
	for i := range p.ConfirmedAnswers {
		a := &p.ConfirmedAnswers[i]
		o := a.Original
		if a.Meaning.PolicyVersion != 0 || a.Status != "active" || a.ID == "" || o.Field == nil || o.Field.Truncated || o.Platform != snap.Platform || !employers[strings.ToLower(o.Employer)] {
			continue
		}
		if a.Scope.Employer != "" && !employers[strings.ToLower(a.Scope.Employer)] {
			continue
		}
		if f.Type == SnapTypeCheckbox && len(f.Options) > 1 && manualDeclaration(f) && a.Meaning.Kind != "answer_only" {
			continue
		}
		if a.Meaning.Kind == "answer_only" || len(a.Scope.ExactJobs) > 0 {
			if !exactJobControl(a, snap, f) {
				continue
			}
		} else if (a.Scope.JobID != "" && !jobs[a.Scope.JobID]) || (f.JobContext != "" && !jobs[o.JobID]) {
			continue
		}
		if normalizeLabel(o.Question) != normalizeLabel(f.Label) || !confirmationGroupMatches(a, snap, f) || normalizeLabel(o.Field.HelpText) != normalizeLabel(f.HelpText) || o.Field.Type != string(f.Type) || !sameOptionSet(o.Field.Options, f.Options) {
			continue
		}
		if a.Scope.Country != "" && !questionCountryMatches(f, a.Scope.Country) || !confirmationCurrent(a.Meaning.ValidUntil) {
			continue
		}
		answer, ok := currentAnswerLabel(f, o.Answer)
		if !ok {
			continue
		}
		if chosen != nil && answer != value {
			return FieldResolution{}, false
		}
		chosen, value = a, answer
	}
	if chosen == nil {
		return FieldResolution{}, false
	}
	return FieldResolution{Ref: f.Ref, Source: SourceMapping, Action: ActionFill, Value: value, Provenance: ProvenanceConfirmedByReviewer, confirmedID: chosen.ID}, true
}

// Only exact factual replay can bridge a missing page title. Never relax
// job-specific signatures, declaration matching or model evidence scope.
func confirmationGroupMatches(a *domain.ConfirmedApplicationAnswer, snap StepSnapshot, f SnapField) bool {
	o := a.Original
	saved, current := normalizeLabel(o.Field.Group), normalizeLabel(f.Group)
	title := o.Field.NativeTitle
	if saved == current && !title {
		return true
	}
	live := verifiedApplicationHeading(snap, f)
	if saved == current {
		return live
	}
	if a.Scope.Level != "question" && a.Scope.Level != "employer" && a.Scope.Level != "equivalent" {
		return false
	}
	if a.Meaning.Kind != "fact" || a.Scope.Platform != "" && a.Scope.Platform != snap.Platform ||
		f.ValidationErr != "" || !accessibleIdentityAgrees(f) || f.BrowserField == nil || f.BrowserField.Recovered != nil ||
		normalizeLabel(f.BrowserField.Group) != current || f.ProfileRecordPath != "" || manualDeclaration(f) {
		return false
	}
	if _, sensitive := requestedVerificationMethods(f); sensitive {
		return false
	}
	switch f.Type {
	case SnapTypeRadio, SnapTypeSelect:
	case SnapTypeText, SnapTypeTextarea:
		if o.Field.InputType != f.InputType || o.Field.Pattern != f.Pattern || o.Field.MaxChars != f.MaxChars || o.Field.MinValue != f.MinValue || o.Field.MaxValue != f.MaxValue || o.Field.StepValue != f.StepValue || f.DateFormat != "" || o.Field.DateFormat != "" {
			return false
		}
	default:
		return false
	}
	return (saved == "" || title && applicationTitle(o.Platform, o.Employer, saved)) && (current == "" || live)
}

// Match both the linked vacancy and the original control constraints.
// A retry can change the listing key, but never the control itself.
func exactJobControl(a *domain.ConfirmedApplicationAnswer, snap StepSnapshot, f SnapField) bool {
	if f.ValidationErr != "" || a.Scope.Level != "question" || a.Meaning.Kind != "answer_only" {
		return false
	}
	for _, id := range a.Scope.ExactJobs {
		if id == "" {
			continue
		}
		if id == f.JobID && a.Original.FieldSignature == f.FieldSignature(snap.Platform) {
			return true
		}
		for _, alias := range snap.listingAliases {
			if id != alias.JobID {
				continue
			}
			candidate := f
			if candidate.JobContext != "" {
				candidate.JobContext = alias.JobContext
			}
			if a.Original.FieldSignature == candidate.FieldSignature(snap.Platform) {
				return true
			}
		}
	}
	return false
}

func confirmationCurrent(validUntil string) bool {
	if validUntil == "" {
		return true
	}
	until, err := time.Parse("2006-01-02", validUntil)
	return err == nil && time.Now().UTC().Before(until.Add(24*time.Hour))
}

// sameOptionSet compares choices as shown, ignoring order and spacing.
func sameOptionSet(saved, current []string) bool {
	if len(saved) != len(current) {
		return false
	}
	counts := map[string]int{}
	for _, o := range saved {
		counts[strings.ToLower(normalizeLabel(o))]++
	}
	for _, o := range current {
		key := strings.ToLower(normalizeLabel(o))
		if counts[key] == 0 {
			return false
		}
		counts[key]--
	}
	return true
}

// currentAnswerLabel returns the saved answer as the current control shows it.
func currentAnswerLabel(f SnapField, answer string) (string, bool) {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return "", false
	}
	if f.Type == SnapTypeCheckbox {
		return canonicalCheckboxAnswer(f, answer)
	}
	if f.Type != SnapTypeRadio && f.Type != SnapTypeSelect {
		return answer, len(f.Options) == 0
	}
	for _, o := range f.Options {
		if strings.EqualFold(normalizeLabel(o), normalizeLabel(answer)) {
			return o, true
		}
	}
	return "", false
}

// aliasMappingLookup finds a reviewer-confirmed mapping saved under an
// earlier identity of this same vacancy. Only confirmed_by_reviewer rows are
// recovered; their binding is still re-read from the current profile and
// passes every check a direct hit does.
func aliasMappingLookup(mapping MappingLookup, snap StepSnapshot, f SnapField) (FieldResolution, bool) {
	for _, alias := range snap.listingAliases {
		candidate := f
		if f.JobContext != "" {
			candidate.JobContext = alias.JobContext
		}
		res, ok := mapping.LookupField(candidate.FieldSignature(snap.Platform), alias.EmployerKey)
		if ok && res.Provenance == ProvenanceConfirmedByReviewer {
			return res, true
		}
	}
	return FieldResolution{}, false
}
