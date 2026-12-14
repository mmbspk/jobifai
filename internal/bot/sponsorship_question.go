package bot

import (
	"regexp"
	"strings"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/questions"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// Sponsorship named as the purpose of a visa or permit is still one question
// about sponsorship, not a separate work-authorization question.
var sponsorshipPurpose = regexp.MustCompile(`sponsorship (for|of) (an? )?(work|employment) (authori[sz]ation|visa|permit)|(work|employment) (authori[sz]ation|visa|permit) sponsorship|visa sponsorship`)

// sponsorshipQuestionResolution answers a Yes/No question asking whether the
// candidate requires sponsorship, now, in the future, or either, from the
// saved sponsorship answers (see currentSponsorship for the scope rule). It
// never reads a work-rights status, so a residency or citizenship entry alone
// never answers it. Questions it cannot read safely return false and continue
// through the normal path.
func sponsorshipQuestionResolution(f SnapField, profile *domain.ResumeProfile) (FieldResolution, bool) {
	yes, no, ok := sponsorshipChoices(f)
	if !ok || !sponsorshipQuestion(f) {
		return FieldResolution{}, false
	}
	value, _, resolved := currentSponsorship(f, profile)
	if !resolved {
		return FieldResolution{Ref: f.Ref, Source: SourceReview, Action: ActionSkip, Pending: f.Required, Reason: PendingMissingProfile, missingDetail: sponsorshipMissingDetail(f, profile)}, true
	}
	answer := no
	if *value {
		answer = yes
	}
	binding := "application_defaults.requires_sponsorship"
	if sponsorshipTiming(f) == "future" {
		binding = "application_defaults.future_requires_sponsorship"
	}
	return FieldResolution{Ref: f.Ref, Source: SourceProfile, Action: ActionFill, Value: answer, BindingKey: binding}, true
}

func sponsorshipQuestion(f SnapField) bool {
	if manualDeclaration(f) {
		return false
	}
	text := strings.ToLower(strings.Join(strings.Fields(f.Label+" "+f.Group+" "+f.HelpText), " "))
	if !strings.Contains(text, "sponsorship") || !matchesAny(text, "require", "need") {
		return false
	}
	// Inverted wording ("able to work without sponsorship") and history
	// ("have you ever required") ask something else.
	if matchesAny(text, "not require", "not need", "don't need", "don't require", "without sponsorship", "without requiring", "without needing", "no sponsorship", "never require",
		"have you ever", "previously", "in the past", "did you", "were you", "your spouse", "your partner", "dependant", "dependent") {
		return false
	}
	// A second question about legal work authorization in the same wording
	// is not answered by a sponsorship flag.
	return !isWorkAuthorizationQuestion(sponsorshipPurpose.ReplaceAllString(text, " "))
}

// sponsorshipChoices returns the current Yes and No labels. One known decline
// choice ("Prefer not to say") may be present and is never chosen.
func sponsorshipChoices(f SnapField) (string, string, bool) {
	if f.Type != SnapTypeRadio && f.Type != SnapTypeSelect || f.Truncated {
		return "", "", false
	}
	meanings, ok := questions.DeriveOptionMeanings(answerkit.Requirement{}, f.Options)
	if !ok {
		return "", "", false
	}
	var yes, no string
	for _, m := range meanings {
		if m.Decline || m.Meaning.Kind != answerkit.Boolean || m.Meaning.Bool == nil {
			continue
		}
		if *m.Meaning.Bool {
			yes = m.Label
		} else {
			no = m.Label
		}
	}
	return yes, no, yes != "" && no != ""
}

// sponsorshipMissingDetail names exactly which sponsorship answer is missing,
// and for which country, so the candidate is asked for that and nothing else.
func sponsorshipMissingDetail(f SnapField, profile *domain.ResumeProfile) string {
	var parts []string
	timing := sponsorshipTiming(f)
	if timing == "current" || timing == "both" {
		if _, _, ok := scopedSponsorship(f, profile, false); !ok {
			parts = append(parts, "whether you currently require sponsorship")
		}
	}
	if timing == "future" || timing == "both" {
		if _, _, ok := scopedSponsorship(f, profile, true); !ok {
			parts = append(parts, "whether you will require sponsorship in the future")
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "a single sponsorship answer for this vacancy")
	}
	var countries []string
	if profile != nil {
		for _, row := range profile.ApplicationDefaults.WorkRights {
			if strings.TrimSpace(row.Country) != "" && vacancyCountryMatches(f, row.Country) {
				countries = append(countries, row.Country)
			}
		}
	}
	if len(countries) == 0 {
		named := vacancyCountries(f)
		if len(named) == 1 {
			country := cases.Title(language.English).String(named[0])
			return "Missing information: your sponsorship answer for " + country + ". You have no work rights saved for " + country + ", so your general sponsorship answer is not used there. Add " + country + " to your work rights with its sponsorship answers."
		}
		place := strings.TrimSpace(f.JobLocation)
		if place == "" {
			place = "this vacancy"
		}
		return "Missing information: your sponsorship answer for the country of " + place + ". The country could not be matched to your saved work rights, so your general sponsorship answer is not used. Add that country to your work rights with its sponsorship answers."
	}
	where := ""
	if len(countries) == 1 {
		where = " for " + countries[0]
	} else {
		where = " (more than one of your work-rights countries matches this vacancy: " + strings.Join(countries, ", ") + ")"
	}
	return "Missing information: " + strings.Join(parts, " and ") + where + ". Add it to your sponsorship answers or to the work rights for that country."
}
