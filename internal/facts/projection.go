// Package facts maintains a rebuildable, owned evidence projection. The profile,
// preferences and confirmation records remain the sources of truth. It neither
// calls a model nor turns extracted text into candidate attestations.
package facts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
)

const ProjectionVersion = 5

type Link struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Relation string `json:"relation"` // context|used_in; never asserts duration
}

type Projection struct {
	Owner          string
	Facts          []answerkit.Fact
	Links          []Link
	SourceRevision string
}

func digest(v any) string {
	raw, _ := json.Marshal(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

func factID(source, path string) string { return digest([]string{source, path}) }

// Build projects accepted saved sources. Confirmations must be loaded separately
// from the owned table; any ResumeProfile.ConfirmedAnswers sidecar is ignored.
// All scalar passages are preserved for retrieval, even when no curated concept
// fits. Only literal, reviewed values receive additional typed entries.
func Build(owner string, profile domain.ResumeProfile, prefs domain.WorkPreferences, confirmations []domain.ConfirmedApplicationAnswer, asOf time.Time) (Projection, error) {
	if strings.TrimSpace(owner) == "" {
		return Projection{}, fmt.Errorf("fact projection requires an owner")
	}
	profile = profile.Clone()
	EnsureRecordIDs(owner, &profile)
	profile.ConfirmedAnswers = nil
	recordIdentities := profileRecordIdentities(owner, profile)
	projection := Projection{Owner: owner, Facts: []answerkit.Fact{}, Links: []Link{}}
	// GetTx decorates these fields for UI entitlement display. They are neither
	// candidate facts nor index inputs; changing a subscription is not a CV edit.
	prefs.TargetRolePlan = ""
	prefs.TargetRoleLimit = 0
	prefs.TargetRoleUnlimited = false
	prefs.TargetRolesRevision = ""
	projection.SourceRevision = digest([]any{profile, prefs, confirmations})
	byPath := map[string]int{}
	addSource := func(source string, input any) error {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		var tree any
		if err = json.Unmarshal(raw, &tree); err != nil {
			return err
		}
		var walk func(string, any)
		walk = func(path string, v any) {
			if source == "preferences" && (path == "/target_role_plan" || path == "/target_role_limit" || path == "/target_role_unlimited" || path == "/target_roles_revision") {
				return
			}
			switch value := v.(type) {
			case map[string]any:
				keys := make([]string, 0, len(value))
				for k := range value {
					if source == "profile" && k == "id" {
						if _, isRecord := recordIdentities[path]; isRecord {
							continue
						}
					}
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					walk(path+"/"+escape(k), value[k])
				}
			case []any:
				for i, item := range value {
					walk(path+"/"+strconv.Itoa(i), item)
				}
			case string:
				if strings.TrimSpace(value) != "" {
					appendScalar(&projection, byPath, source, path, answerkit.Value{Kind: answerkit.Text, String: value}, recordIdentities)
				}
			case bool:
				appendScalar(&projection, byPath, source, path, answerkit.Value{Kind: answerkit.Boolean, Bool: &value}, recordIdentities)
			case float64:
				appendScalar(&projection, byPath, source, path, answerkit.Value{Kind: answerkit.Number, Numeric: &value}, recordIdentities)
			}
		}
		walk("", tree)
		return nil
	}
	if err := addSource("profile", profile); err != nil {
		return Projection{}, err
	}
	if err := addSource("preferences", prefs); err != nil {
		return Projection{}, err
	}
	bind := func(source, path, concept string, q map[string]string) {
		if i, ok := byPath[source+path]; ok {
			projection.Facts[i].Concept = concept
			projection.Facts[i].Qualifiers = q
		}
	}
	personal := map[string]string{"name": "contact.first_name", "surname": "contact.last_name", "headline": "contact.headline", "email": "contact.email", "phone": "contact.phone", "country": "contact.country", "city": "contact.city", "address": "contact.address", "zip_code": "contact.postcode"}
	for field, concept := range personal {
		bind("profile", "/personal_information/"+field, concept, nil)
	}
	for _, field := range []string{"github", "linkedin"} {
		bind("profile", "/personal_information/"+field, "contact.link", map[string]string{"kind": field})
	}
	defaults := map[string]string{"notice_period": "notice", "availability": "availability", "earliest_start_date": "start_date", "requires_sponsorship": "sponsorship.current", "future_requires_sponsorship": "sponsorship.future", "travel_conditions": "travel", "working_hours": "working_hours", "commute_conditions": "commute"}
	for field, concept := range defaults {
		bind("profile", "/application_defaults/"+field, concept, nil)
	}
	if i, ok := byPath["profile/application_defaults/earliest_start_date"]; ok {
		if _, err := time.Parse("2006-01-02", projection.Facts[i].Value.String); err == nil {
			projection.Facts[i].Value.Kind = answerkit.Date
		}
	}
	if salary := profile.ApplicationDefaults.SalaryRange; salary != nil {
		bounds := answerkit.Interval{Minimum: salary.Minimum, Maximum: salary.Maximum}
		if bounds.Validate() == nil {
			q := map[string]string{"currency": salary.Currency, "pay_period": salary.PayPeriod, "basis": salary.Basis}
			if salary.IncludesBenefits != nil {
				q["includes_benefits"] = strconv.FormatBool(*salary.IncludesBenefits)
			}
			_, _, salaryPath := identityForPath(owner, "profile", "/application_defaults/salary_range", *salary, recordIdentities)
			f := answerkit.Fact{ID: factID("profile", salaryPath), Owner: owner, Concept: "salary", Kind: "fact", Status: "current", Authority: "supplied", Qualifiers: q, Value: answerkit.Value{Kind: answerkit.Range, Unit: strings.ToUpper(strings.TrimSpace(salary.Currency)), Bounds: &bounds}, Scope: answerkit.Scope{Conditions: strings.TrimSpace(salary.Details + " " + salary.BenefitsDetails)}}
			for _, field := range []string{"minimum", "maximum", "currency", "pay_period", "basis", "includes_benefits", "benefits_details", "details"} {
				if index, ok := byPath["profile/application_defaults/salary_range/"+field]; ok {
					f.Evidence = append(f.Evidence, projection.Facts[index].Evidence...)
					f.Dependencies = append(f.Dependencies, projection.Facts[index].ID)
				}
			}
			projection.Facts = append(projection.Facts, f)
		}
	}
	for i := range profile.Skills {
		bind("profile", fmt.Sprintf("/skills/%d", i), "skill", map[string]string{"skill": profile.Skills[i]})
	}
	for i, right := range profile.ApplicationDefaults.WorkRights {
		prefix := fmt.Sprintf("/application_defaults/work_rights/%d/", i)
		q := map[string]string{"country": right.Country}
		for field, concept := range map[string]string{"status": "work_rights.status", "visa_type": "work_rights.visa_type", "visa_expiry_date": "work_rights.visa_expiry", "work_restrictions": "work_rights.restrictions", "requires_sponsorship": "sponsorship.current", "future_requires_sponsorship": "sponsorship.future"} {
			bind("profile", prefix+field, concept, q)
			if index, ok := byPath["profile"+prefix+field]; ok {
				// Restrictions and details are conditions, not ignorable decoration.
				projection.Facts[index].Scope.Conditions = strings.TrimSpace(right.WorkRestrictions + " " + right.Details)
				if field == "status" || field == "visa_type" {
					projection.Facts[index].ValidUntil = right.VisaExpiryDate
				}
				if _, err := time.Parse("2006-01-02", projection.Facts[index].Value.String); field == "visa_expiry_date" && err == nil {
					projection.Facts[index].Value.Kind = answerkit.Date
				}
			}
		}
	}
	for i, language := range profile.Languages {
		bind("profile", fmt.Sprintf("/languages/%d/language", i), "language", map[string]string{"language": language.Language})
		bind("profile", fmt.Sprintf("/languages/%d/proficiency", i), "language.proficiency", map[string]string{"language": language.Language})
	}
	for i, education := range profile.EducationDetails {
		for field, concept := range map[string]string{"education_level": "education.level", "field_of_study": "education.subject", "institution": "education.institution"} {
			bind("profile", fmt.Sprintf("/education_details/%d/%s", i, field), concept, map[string]string{"record": education.ID, "institution": education.Institution})
		}
	}
	for i, credential := range profile.Certifications {
		bind("profile", fmt.Sprintf("/certifications/%d/name", i), "credential", map[string]string{"credential": credential.Name, "issuer": credential.Issuer})
	}
	// Custom answers are evidence about their original question, not globally
	// reusable phrases or knowledge of arbitrary concepts.
	for i, custom := range profile.ApplicationDefaults.CustomAnswers {
		if index, ok := byPath[fmt.Sprintf("profile/application_defaults/custom_answers/%d/answer", i)]; ok {
			projection.Facts[index].Scope = answerkit.Scope{Question: custom.Question, Employer: custom.Employer, Job: custom.JobID}
			projection.Facts[index].Qualifiers = map[string]string{"country": custom.Country}
		}
	}
	// form_answers may contain exact mapping keys. Keep their identity explicit;
	// later semantic interpretation cannot silently expand their authority.
	for key := range profile.ApplicationDefaults.FormAnswers {
		if i, ok := byPath["profile/application_defaults/form_answers/"+escape(key)]; ok {
			projection.Facts[i].Scope.Question = "form_answers:" + key
		}
	}
	for i, experience := range profile.ExperienceDetails {
		prefix := fmt.Sprintf("/experience_details/%d/", i)
		for field, concept := range map[string]string{"company": "employment.company", "position": "employment.position", "employment_period": "employment.period"} {
			bind("profile", prefix+field, concept, map[string]string{"record": experience.ID})
		}
		for j, skill := range experience.SkillsAcquired {
			path := prefix + "skills_acquired/" + strconv.Itoa(j)
			bind("profile", path, "skill", map[string]string{"skill": skill, "record": experience.ID})
			linkContext(&projection, byPath, "profile", path, prefix+"employment_period", "context")
			linkContext(&projection, byPath, "profile", path, prefix+"company", "used_in")
		}
	}
	for i, project := range profile.Projects {
		for j, skill := range project.Technologies {
			prefix := fmt.Sprintf("/projects/%d/", i)
			path := prefix + "technologies/" + strconv.Itoa(j)
			bind("profile", path, "skill", map[string]string{"skill": skill, "project": project.Name})
			linkContext(&projection, byPath, "profile", path, prefix+"name", "used_in")
			linkContext(&projection, byPath, "profile", path, prefix+"description", "context")
		}
	}
	addDerivedDurations(&projection, byPath, profile, asOf)
	for _, a := range confirmations {
		if a.Meaning.Kind == "answer_only" || len(a.Scope.ExactJobs) > 0 || a.Status != "active" || a.ID == "" || a.Revision < 1 || strings.TrimSpace(a.Meaning.Statement) == "" {
			continue
		}
		// Preserve confirmed meaning and scope, but do not guess a normalized
		// boolean, numeric value or verification method from free-form wording.
		scope := answerkit.Scope{Employer: a.Scope.Employer, Job: a.Scope.JobID, Platform: a.Scope.Platform, Conditions: a.Meaning.Conditions}
		if a.Scope.Level == "question" {
			scope.Question = a.Original.FieldSignature
			if scope.Question == "" {
				scope.Question = a.Original.Question
			}
		} else if a.Scope.Level != "employer" && a.Scope.Level != "equivalent" {
			continue
		}
		if a.Scope.Level == "employer" && scope.Employer == "" {
			continue
		}
		path := "/confirmed_answers/" + escape(a.ID) + "/meaning/statement"
		f := answerkit.Fact{ID: factID("confirmation", path), Owner: owner, Concept: "source.statement", Kind: "fact", Status: "current", Authority: "confirmed", Value: answerkit.Value{Kind: answerkit.Text, String: a.Meaning.Statement}, Scope: scope, ValidUntil: a.Meaning.ValidUntil, Evidence: []answerkit.Evidence{{Source: "confirmation", Path: path, Revision: strconv.FormatInt(a.Revision, 10), Quote: a.Meaning.Statement}}}
		if a.Scope.Country != "" {
			f.Qualifiers = map[string]string{"country": a.Scope.Country}
		}
		if a.Meaning.Kind == "verification_consent" {
			f.Kind = "permission"
		}
		projection.Facts = append(projection.Facts, f)
		if typed, ok := typedConfirmation(a, f); ok {
			projection.Facts = append(projection.Facts, typed)
		}
	}
	return projection, nil
}

func escape(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1") }

func appendScalar(p *Projection, indices map[string]int, source, path string, v answerkit.Value, records map[string]recordIdentity) {
	quote := v.String
	if v.Kind != answerkit.Text {
		raw, _ := json.Marshal(v)
		quote = string(raw)
	}
	if source != "profile" {
		records = nil
	}
	recordID, recordRevision, recordPath := identityForPath(p.Owner, source, path, v, records)
	f := answerkit.Fact{ID: factID(source, recordPath), Owner: p.Owner, Concept: "source.statement", Value: v, Authority: "supplied", Kind: "fact", Status: "current", Evidence: []answerkit.Evidence{{Source: source, Path: path, RecordID: recordID, RecordRevision: recordRevision, RecordPath: recordPath, Revision: digest(v), Quote: quote}}}
	indices[source+path] = len(p.Facts)
	p.Facts = append(p.Facts, f)
}

func linkContext(p *Projection, indices map[string]int, source, from, to, relation string) {
	f, ok := indices[source+from]
	if !ok {
		return
	}
	t, ok := indices[source+to]
	if !ok {
		return
	}
	p.Links = append(p.Links, Link{From: p.Facts[f].ID, To: p.Facts[t].ID, Relation: relation})
}
