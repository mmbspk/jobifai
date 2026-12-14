package bot

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

// Regression corpus for reusing information the candidate already supplied.
// Fixtures are sanitized: invented people, employers and listing numbers.

const compoundSponsorshipQuestion = "Do you currently require, or might you require in the future, sponsorship for work authorization or to transfer or extend your current visa?*"

func boolPtr(v bool) *bool { return &v }

// A candidate with permanent residency in one country and citizenship in
// another, whose general answers say no sponsorship now or later, and whose
// country rows carry no sponsorship flags.
func residentProfile() *domain.ResumeProfile {
	p := basicProfile()
	p.ApplicationDefaults.RequiresSponsorship = boolPtr(false)
	p.ApplicationDefaults.FutureRequiresSponsorship = boolPtr(false)
	p.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{
		{Country: "Australia", Status: "Australian permanent resident"},
		{Country: "Germany", Status: "Citizen"},
	}
	return p
}

func sponsorshipSelect(label string, options ...string) SnapField {
	if len(options) == 0 {
		options = []string{"Yes", "No"}
	}
	return SnapField{Ref: "f0", Type: SnapTypeSelect, Label: label, Options: options, Required: true, JobLocation: "Sydney, New South Wales, Australia"}
}

func interpretOne(t *testing.T, si *StepInterpreter, snap StepSnapshot, p *domain.ResumeProfile) FieldResolution {
	t.Helper()
	result, err := si.InterpretStep(context.Background(), snap, p)
	require.NoError(t, err)
	require.Len(t, result.Fields, 1)
	return result.Fields[0]
}

func TestCompoundSponsorshipIsAnsweredFromSavedAnswersWithoutAModel(t *testing.T) {
	_, cfg, knowledgeBase, _ := knowledgeFixture(t)
	p := residentProfile()
	// The saved profile marks the projection dirty and the catalog is empty,
	// as on the first application after an upgrade.
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	paraphrases := []SnapField{
		sponsorshipSelect(compoundSponsorshipQuestion),
		sponsorshipSelect(compoundSponsorshipQuestion, "No", "Yes"),
		{Ref: "f0", Type: SnapTypeRadio, Label: "Will you now or in the future require visa sponsorship?", Options: []string{"Yes", "No"}, Required: true, JobLocation: "Sydney, Australia"},
		sponsorshipSelect("Do you require sponsorship to work in Australia?"),
		sponsorshipSelect("Will you require employment visa sponsorship now or in the future?", "Yes", "No", "Prefer not to say"),
	}
	for _, field := range paraphrases {
		model := &stubLLM{}
		got := interpretOne(t, &StepInterpreter{LLM: model, Knowledge: knowledgeBase, KnowledgeUser: "first"}, makeSnap(field), p)
		assert.False(t, got.Pending, field.Label)
		assert.Equal(t, SourceProfile, got.Source, field.Label)
		assert.Equal(t, "No", got.Value, field.Label)
		assert.Zero(t, model.calls, "saved answers need no model request: %s", field.Label)
	}
}

func TestCompoundSponsorshipOrRule(t *testing.T) {
	field := sponsorshipSelect(compoundSponsorshipQuestion)
	for _, tc := range []struct {
		name            string
		current, future *bool
		row             domain.ApplicationWorkRight
		want            string // "" means unknown
	}{
		{name: "both no", current: boolPtr(false), future: boolPtr(false), want: "No"},
		{name: "current yes, future unknown", current: boolPtr(true), want: "Yes"},
		{name: "future yes, current no", current: boolPtr(false), future: boolPtr(true), want: "Yes"},
		{name: "future yes, current unknown", future: boolPtr(true), want: "Yes"},
		{name: "current no, future unknown", current: boolPtr(false), want: ""},
		{name: "nothing saved", want: ""},
		{name: "country row says yes over general no", current: boolPtr(false), future: boolPtr(false), row: domain.ApplicationWorkRight{Country: "Australia", FutureRequiresSponsorship: boolPtr(true)}, want: "Yes"},
		{name: "country row says no over general yes", current: boolPtr(true), future: boolPtr(true), row: domain.ApplicationWorkRight{Country: "Australia", RequiresSponsorship: boolPtr(false), FutureRequiresSponsorship: boolPtr(false)}, want: "No"},
		{name: "silent country row uses the general answer", current: boolPtr(false), future: boolPtr(false), row: domain.ApplicationWorkRight{Country: "Australia", Status: "Citizen"}, want: "No"},
		{name: "status alone never answers", row: domain.ApplicationWorkRight{Country: "Australia", Status: "Australian permanent resident"}, want: ""},
		{name: "no work rights for the vacancy country", current: boolPtr(false), future: boolPtr(false), row: domain.ApplicationWorkRight{Country: "Germany", Status: "Citizen"}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := basicProfile()
			p.ApplicationDefaults.RequiresSponsorship, p.ApplicationDefaults.FutureRequiresSponsorship = tc.current, tc.future
			row := tc.row
			if row.Country == "" {
				// The candidate's own country with a known status and no flags.
				row = domain.ApplicationWorkRight{Country: "Australia", Status: "Citizen"}
			}
			p.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{row}
			got, ok := sponsorshipQuestionResolution(field, p)
			require.True(t, ok)
			if tc.want == "" {
				assert.True(t, got.Pending)
				assert.Equal(t, PendingMissingProfile, got.Reason, "unknown is missing information, never No")
				assert.Contains(t, got.missingDetail, "Missing information:")
				return
			}
			assert.False(t, got.Pending)
			assert.Equal(t, tc.want, got.Value)
		})
	}
}

// A general "No" is never sent for a country where the candidate has no
// saved work rights.
func TestGeneralSponsorshipIsNeverSentForACountryWithoutWorkRights(t *testing.T) {
	p := residentProfile()
	us := sponsorshipSelect(compoundSponsorshipQuestion)
	us.JobLocation = "Austin, Texas, United States"
	got, ok := sponsorshipQuestionResolution(us, p)
	require.True(t, ok)
	assert.True(t, got.Pending)
	assert.Equal(t, PendingMissingProfile, got.Reason)
	assert.Contains(t, got.missingDetail, "your sponsorship answer for United States")

	model := &stubLLM{proposals: []LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: "application_defaults.requires_sponsorship", Value: "No"}}}
	resolved := interpretOne(t, &StepInterpreter{LLM: model}, makeSnap(us), p)
	assert.NotEqual(t, "No", resolved.Value, "the model path cannot send the general answer either")
	assert.True(t, resolved.Pending)
	assert.Equal(t, PendingMissingProfile, resolved.Reason)

	named := sponsorshipSelect("Do you require sponsorship to work in the United States?")
	got, _ = sponsorshipQuestionResolution(named, p)
	assert.True(t, got.Pending, "a question naming a country without rights is missing even for a local vacancy")

	// The candidate's own country with a known status still uses the general
	// answer for the timing the row leaves out.
	australia := sponsorshipSelect(compoundSponsorshipQuestion)
	got, _ = sponsorshipQuestionResolution(australia, p)
	assert.Equal(t, "No", got.Value)
	germany := sponsorshipSelect(compoundSponsorshipQuestion)
	germany.JobLocation = "Berlin, Germany"
	got, _ = sponsorshipQuestionResolution(germany, p)
	assert.Equal(t, "No", got.Value)
}

// The vacancy must resolve to the country of one of the candidate's
// work-rights rows. Anything unresolved is missing, never Yes or No.
func TestSponsorshipNeedsAResolvedVacancyCountry(t *testing.T) {
	p := residentProfile()
	at := func(location string) FieldResolution {
		field := sponsorshipSelect(compoundSponsorshipQuestion)
		field.JobLocation = location
		got, ok := sponsorshipQuestionResolution(field, p)
		require.True(t, ok, location)
		return got
	}
	for _, location := range []string{"Bangalore, India", "Somewhere Remote", "", "London, Ontario", "Melbourne, Florida", "Sydney, Nova Scotia", "Perth", "Dublin, CA", "Vancouver, WA"} {
		got := at(location)
		assert.True(t, got.Pending, location)
		assert.Equal(t, PendingMissingProfile, got.Reason, location)
		assert.Empty(t, got.Value, "never Yes or No for %q", location)
		assert.Contains(t, got.missingDetail, "Missing information:", location)
	}
	assert.Contains(t, at("Bangalore, India").missingDetail, "the country of Bangalore, India")
	for location, want := range map[string]string{
		"Greater Sydney Area (Remote)":       "No",
		"Brisbane, QLD":                      "No",
		"Sydney, New South Wales, Australia": "No",
		"Munich, Bavaria":                    "No",
		"Berlin, Germany":                    "No",
	} {
		got := at(location)
		assert.False(t, got.Pending, location)
		assert.Equal(t, want, got.Value, location)
	}
	// An explicit country name outside the region list still resolves from
	// the location's own words.
	india := residentProfile()
	india.ApplicationDefaults.WorkRights = append(india.ApplicationDefaults.WorkRights, domain.ApplicationWorkRight{Country: "India", Status: "Citizen"})
	field := sponsorshipSelect(compoundSponsorshipQuestion)
	field.JobLocation = "Bangalore, India"
	got, _ := sponsorshipQuestionResolution(field, india)
	assert.Equal(t, "No", got.Value)
	// No work-rights rows at all: the general answer alone never answers.
	general := basicProfile()
	general.ApplicationDefaults.FutureRequiresSponsorship = boolPtr(false)
	got, _ = sponsorshipQuestionResolution(sponsorshipSelect(compoundSponsorshipQuestion), general)
	assert.True(t, got.Pending)
}

// Region names that contain another place's name never name that place.
func TestJoinedRegionNamesDoNotMatchOtherCountries(t *testing.T) {
	newEngland := SnapField{JobLocation: "Boston, New England"}
	assert.False(t, questionCountryMatches(newEngland, "United Kingdom"))
	assert.False(t, vacancyCountryMatches(newEngland, "United Kingdom"))
	assert.False(t, vacancyCountryMatches(newEngland, "Niger"))
	assert.False(t, vacancyCountryMatches(SnapField{JobLocation: "Portland, New England"}, "NE"), "the joined token is not an alias")
	assert.True(t, vacancyCountryMatches(newEngland, "United States"))
	assert.True(t, vacancyCountryMatches(SnapField{JobLocation: "Niamey, Niger"}, "Niger"))
	assert.True(t, vacancyCountryMatches(SnapField{JobLocation: "Vancouver, British Columbia"}, "Canada"), "British Columbia is not British")
	assert.False(t, vacancyCountryMatches(SnapField{JobLocation: "Belfast, Northern Ireland"}, "Ireland"))
	assert.True(t, vacancyCountryMatches(SnapField{JobLocation: "Belfast, Northern Ireland"}, "United Kingdom"))
	assert.True(t, questionCountryMatches(SnapField{JobLocation: "Sydney, New South Wales, Australia"}, "Australia"))
	assert.False(t, questionCountryMatches(SnapField{JobLocation: "Sydney, New South Wales, Australia"}, "United Kingdom"))

	p := residentProfile()
	p.ApplicationDefaults.WorkRights = append(p.ApplicationDefaults.WorkRights, domain.ApplicationWorkRight{Country: "Niger", Status: "Citizen"})
	field := sponsorshipSelect(compoundSponsorshipQuestion)
	field.JobLocation = "Hartford, New England"
	got, _ := sponsorshipQuestionResolution(field, p)
	assert.True(t, got.Pending, "a New England vacancy never matches a Niger row")
}

func TestMissingSponsorshipNamesExactlyWhatIsMissing(t *testing.T) {
	p := basicProfile()
	p.ApplicationDefaults.RequiresSponsorship = boolPtr(false)
	p.ApplicationDefaults.FutureRequiresSponsorship = nil
	p.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{{Country: "Australia", Status: "Citizen"}}
	field := sponsorshipSelect(compoundSponsorshipQuestion)
	got, ok := sponsorshipQuestionResolution(field, p)
	require.True(t, ok)
	assert.Contains(t, got.missingDetail, "whether you will require sponsorship in the future for Australia")
	assert.NotContains(t, got.missingDetail, "currently require")

	// The model path cannot turn the locally established gap into a
	// verification problem.
	model := &stubLLM{proposals: []LLMFieldProposal{{Ref: "f0", Action: "skip"}}}
	p.ConfirmedAnswers = []domain.ConfirmedApplicationAnswer{{ID: "unrelated", Status: "active", Revision: 1, Meaning: domain.AnswerMeaning{Statement: "Unrelated", Kind: "fact"}, Scope: domain.AnswerReuseScope{Level: "equivalent"}}}
	resolved := interpretOne(t, &StepInterpreter{LLM: model}, makeSnap(field), p)
	assert.Equal(t, PendingMissingProfile, resolved.Reason)
	assert.Equal(t, got.missingDetail, resolved.missingDetail)
	assert.Equal(t, domain.ApplicationAnswerCategoryMissing, domain.ApplicationAnswerCategory("required", answerReviewReason(resolved)))
}

func TestSponsorshipWordingThatAsksSomethingElseIsNotRead(t *testing.T) {
	p := residentProfile()
	for _, label := range []string{
		"Are you able to work in Australia without sponsorship?",
		"Have you ever required visa sponsorship from an employer?",
		"Are you legally authorized to work in Australia, and will you require sponsorship?",
		"Does your partner require sponsorship?",
	} {
		_, ok := sponsorshipQuestionResolution(sponsorshipSelect(label), p)
		assert.False(t, ok, label)
	}
	_, ok := sponsorshipQuestionResolution(sponsorshipSelect(compoundSponsorshipQuestion, "Yes", "No", "Maybe"), p)
	assert.False(t, ok, "choices other than Yes and No are not read locally")
}

const recordingConsentQuestion = "During the interview we use an AI note taker to record and transcribe the call. Recording is voluntary and you may opt out at any time.*"

func recordingField() SnapField {
	return SnapField{Ref: "f0", Type: SnapTypeSelect, Label: recordingConsentQuestion, Options: []string{"I consent", "I do not consent"}, Required: true, JobID: "listing-uuid-new"}
}

// A legacy confirmation recorded under an earlier attempt's listing key, with
// the broad scope and plain fact kind older quick confirmations used.
func recordingConfirmation(id, answer, employer string) domain.ConfirmedApplicationAnswer {
	return domain.ConfirmedApplicationAnswer{ID: id, Status: "active", Revision: 1,
		Original: domain.ConfirmedAnswerOriginal{Question: recordingConsentQuestion, Answer: answer, Platform: "linkedin", Employer: employer, JobID: "listing-uuid-old",
			Field: &domain.ApplicationAnswerField{Version: 1, Type: "select", Options: []string{"I consent", "I do not consent"}, Required: true}},
		Meaning: domain.AnswerMeaning{Statement: "Question: " + recordingConsentQuestion + "\nConfirmed answer: " + answer, Kind: "fact"},
		Scope:   domain.AnswerReuseScope{Level: "equivalent"}}
}

func retrySnap(field SnapField) StepSnapshot {
	snap := makeSnap(field)
	snap.EmployerKey = "linkedin:listing:4100000001"
	snap.listingAliases = []listingAlias{{EmployerKey: "linkedin:listing:listing-uuid-old", JobID: "listing-uuid-old"}}
	return snap
}

func TestConfirmedRecordingConsentIsFoundAgainOnARetryOfTheSameListing(t *testing.T) {
	p := basicProfile()
	p.ConfirmedAnswers = []domain.ConfirmedApplicationAnswer{recordingConfirmation("c1", "I consent", "linkedin:listing:listing-uuid-old")}
	model := &stubLLM{}
	snap := retrySnap(recordingField())
	got := interpretOne(t, &StepInterpreter{LLM: model}, snap, p)
	assert.False(t, got.Pending)
	assert.Equal(t, "I consent", got.Value)
	assert.Equal(t, "c1", got.confirmedID)
	assert.Zero(t, model.calls)
	assert.True(t, confirmedResolutionUsed(p, snap, recordingField(), got), "recorded as confirmed information, not a new request")

	reordered := recordingField()
	reordered.Options = []string{"I do not consent", "I consent"}
	assert.Equal(t, "I consent", interpretOne(t, &StepInterpreter{LLM: model}, retrySnap(reordered), p).Value, "choice order is not meaning")
}

func TestConfirmedPermissionsAreNeverBroadened(t *testing.T) {
	needsPermission := func(t *testing.T, p *domain.ResumeProfile, snap StepSnapshot) {
		t.Helper()
		got := interpretOne(t, &StepInterpreter{LLM: &stubLLM{}}, snap, p)
		assert.True(t, got.Pending)
		assert.Equal(t, PendingNeedsPermission, got.Reason)
		assert.Equal(t, domain.ApplicationAnswerCategoryPermission, domain.ApplicationAnswerCategory("required", answerReviewReason(got)))
	}
	p := basicProfile()
	p.ConfirmedAnswers = []domain.ConfirmedApplicationAnswer{recordingConfirmation("c1", "I consent", "linkedin:listing:listing-uuid-old")}

	t.Run("another employer", func(t *testing.T) {
		snap := retrySnap(recordingField())
		snap.listingAliases = nil
		needsPermission(t, p, snap)
	})
	t.Run("changed terms", func(t *testing.T) {
		field := recordingField()
		field.Label = "During the interview we use an AI note taker to record and transcribe the call and share it with our hiring partners.*"
		needsPermission(t, p, retrySnap(field))
	})
	t.Run("different choices", func(t *testing.T) {
		field := recordingField()
		field.Options = []string{"I consent", "I do not consent", "Ask me at the interview"}
		needsPermission(t, p, retrySnap(field))
	})
	t.Run("never inferred from profile facts", func(t *testing.T) {
		needsPermission(t, basicProfile(), retrySnap(recordingField()))
	})
	t.Run("two different saved decisions", func(t *testing.T) {
		both := *p
		both.ConfirmedAnswers = append(append([]domain.ConfirmedApplicationAnswer(nil), p.ConfirmedAnswers...), recordingConfirmation("c2", "I do not consent", "linkedin:listing:4100000001"))
		needsPermission(t, &both, retrySnap(recordingField()))
	})
	t.Run("expired decision", func(t *testing.T) {
		expired := *p
		expired.ConfirmedAnswers = []domain.ConfirmedApplicationAnswer{recordingConfirmation("c1", "I consent", "linkedin:listing:listing-uuid-old")}
		expired.ConfirmedAnswers[0].Meaning.ValidUntil = "2020-01-01"
		needsPermission(t, &expired, retrySnap(recordingField()))
	})
}

func TestIdentityCheckPermissionIsFoundAgainOnARetry(t *testing.T) {
	label := "Example Co uses a vendor to verify your identity through a government-issued ID and a facial scan as part of hiring. Do you consent?*"
	field := SnapField{Ref: "f0", Type: SnapTypeSelect, Label: label, Options: []string{"Yes, I consent", "No, I do not consent"}, Required: true}
	p := basicProfile()
	c := recordingConfirmation("id1", "Yes, I consent", "linkedin:listing:listing-uuid-old")
	c.Original.Question = label
	c.Original.Field.Options = field.Options
	c.Scope.Level = "question"
	c.Scope.Employer, c.Scope.Platform = "linkedin:listing:listing-uuid-old", "linkedin"
	p.ConfirmedAnswers = []domain.ConfirmedApplicationAnswer{c}
	got := interpretOne(t, &StepInterpreter{LLM: &stubLLM{}}, retrySnap(field), p)
	assert.Equal(t, "Yes, I consent", got.Value)
	assert.Equal(t, "id1", got.confirmedID)
}

func TestEarlierAttemptsOfTheSameListingAreAliases(t *testing.T) {
	db := openMappingDB(t)
	for _, row := range [][]string{
		{"a1", "listing-uuid-old", "https://www.linkedin.com/jobs/view/4100000001/"},
		{"a2", "listing-uuid-other", "https://www.linkedin.com/jobs/view/4100000002/"},
		{"a3", "4100000001", "https://www.linkedin.com/jobs/view/4100000001?trk=search"},
	} {
		_, err := db.Exec(`INSERT INTO apply_attempts(id,user_id,platform,job_id,url) VALUES(?,?,?,?,?)`, row[0], "candidate", "linkedin", row[1], row[2])
		require.NoError(t, err)
	}
	_, err := db.Exec(`INSERT INTO apply_attempts(id,user_id,platform,job_id,url) VALUES('a4','someone-else','linkedin','listing-uuid-foreign','https://www.linkedin.com/jobs/view/4100000001/')`)
	require.NoError(t, err)
	b := &Bot{cfg: Config{DB: db, UserID: "candidate"}}
	job := linkedInJob{ID: "listing-uuid-new", URL: "https://www.linkedin.com/jobs/view/4100000001/", Title: "Coordinator", Location: "Sydney, Australia"}
	assert.Equal(t, "4100000001", canonicalListingID("linkedin", job.URL))
	aliases := b.sameListingAliases(context.Background(), "linkedin", job, "linkedin:listing:4100000001")
	keys := map[string]bool{}
	for _, a := range aliases {
		keys[a.EmployerKey] = true
	}
	assert.True(t, keys["linkedin:listing:listing-uuid-old"], "an earlier attempt at the same listing")
	assert.True(t, keys["linkedin:listing:listing-uuid-new"], "this attempt's own job ID")
	assert.False(t, keys["linkedin:listing:listing-uuid-other"], "another listing is another vacancy")
	assert.False(t, keys["linkedin:listing:listing-uuid-foreign"], "another user's attempts are never read")
	assert.False(t, keys["linkedin:listing:4100000001"], "the current key is not repeated")
}

func TestLegacyReviewerMappingIsFoundAgainUnderAnEarlierListingKey(t *testing.T) {
	db := openMappingDB(t)
	current := linkedInJob{ID: "listing-uuid-new", URL: "https://www.linkedin.com/jobs/view/4100000001/", Title: "Coordinator", Location: "Sydney, Australia"}
	old := current
	old.ID = "listing-uuid-old"
	field := SnapField{Ref: "f0", Type: SnapTypeText, Label: "How did you hear about this role?", Required: true}
	snap := makeSnap(field)
	scopeJobDependentFields(&snap, current)
	require.NotEmpty(t, snap.Fields[0].JobContext)
	snap.EmployerKey = "linkedin:listing:4100000001"
	saved := snap.Fields[0]
	saved.JobContext = jobContextFor(old)
	_, err := db.Exec(`INSERT INTO form_field_mappings(id,field_sig,field_label,field_type,action,intent_type,binding_key,provenance,user_id,employer_key,platform,schema_version) VALUES('m1',?,?,'text','fill','profile','application_defaults.form_answers.mapping_m1','confirmed_by_reviewer','candidate','linkedin:listing:listing-uuid-old','linkedin',4)`, saved.FieldSignature("linkedin"), field.Label)
	require.NoError(t, err)
	p := basicProfile()
	p.ApplicationDefaults.FormAnswers = map[string]string{"mapping_m1": "Company website"}
	store := &DBMappingStore{DB: db, UserID: "candidate"}

	model := &stubLLM{}
	without := interpretOne(t, &StepInterpreter{LLM: model, Mapping: store}, snap, p)
	assert.NotEqual(t, "Company website", without.Value, "without the earlier identity the mapping is not found")

	snap.listingAliases = []listingAlias{{EmployerKey: "linkedin:listing:listing-uuid-old", JobID: old.ID, JobContext: jobContextFor(old)}}
	model = &stubLLM{}
	got := interpretOne(t, &StepInterpreter{LLM: model, Mapping: store}, snap, p)
	assert.False(t, got.Pending)
	assert.Equal(t, SourceMapping, got.Source)
	assert.Equal(t, "Company website", got.Value)
	assert.Zero(t, model.calls)
}

func TestOwnedFactsAnswerWithAnEmptyCatalogAndADirtyProjection(t *testing.T) {
	db, cfg, knowledgeBase, _ := knowledgeFixture(t)
	p := basicProfile()
	p.ApplicationDefaults.EarliestStartDate = "2027-02-01"
	p.ExperienceDetails = []domain.ExperienceDetail{{Company: "Example Clinic", Position: "Coordinator", EmploymentPeriod: "01/2018 - 01/2022", SkillsAcquired: []string{"Payroll"}}}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	// First run after an upgrade: no projection has been built yet.
	_, err := db.Exec(`DELETE FROM candidate_fact_projections WHERE user_id='first'`)
	require.NoError(t, err)
	for _, tc := range []struct {
		field SnapField
		want  string
	}{
		{SnapField{Ref: "f0", Type: SnapTypeNumber, Label: "How many years of experience do you have with payroll?", Required: true}, "4"},
		{SnapField{Ref: "f0", Type: SnapTypeText, Label: "How many years of work experience do you have?", Required: true}, "4"},
		{SnapField{Ref: "f0", Type: SnapTypeRadio, Label: "How many years of experience do you have with Payroll?", Options: []string{"Less than 1 year", "1-3 years", "4-6 years", "7+ years"}, Required: true}, "4-6 years"},
		{SnapField{Ref: "f0", Type: SnapTypeText, InputType: "date", DateFormat: "YYYY-MM-DD", Label: "When can you start?", Required: true}, "2027-02-01"},
	} {
		model := &stubLLM{}
		got := interpretOne(t, &StepInterpreter{LLM: model, Knowledge: knowledgeBase, KnowledgeUser: "first"}, makeSnap(tc.field), p)
		assert.Equal(t, SourceFact, got.Source, tc.field.Label)
		assert.Equal(t, tc.want, got.Value, tc.field.Label)
		assert.Empty(t, got.factMeaning, "a local reading has no shared meaning to report against")
		assert.Zero(t, model.calls, tc.field.Label)
	}
	var meanings, sightings int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM question_meanings`).Scan(&meanings))
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM question_meaning_sightings`).Scan(&sightings))
	assert.Zero(t, meanings, "local readings are never shared")
	assert.Zero(t, sightings)

	// A skill the candidate never listed is not answered, and never as zero.
	model := &stubLLM{}
	unknown := SnapField{Ref: "f0", Type: SnapTypeNumber, Label: "How many years of experience do you have with forklifts?", Required: true}
	got := interpretOne(t, &StepInterpreter{LLM: model, Knowledge: knowledgeBase, KnowledgeUser: "first"}, makeSnap(unknown), p)
	assert.NotEqual(t, SourceFact, got.Source)
	assert.Equal(t, 1, model.calls, "an unknown skill goes to the checked model path")
}

func TestLocalReadingsStayNarrow(t *testing.T) {
	for _, text := range []string{
		"How many years of experience do you have in a similar role?",
		"How many years of experience do you have with our clients?",
		"How many years of experience do you have?",
		"How many years of experience do you have in total?",
	} {
		_, ok := knowledge.LocalMeaning(questions.Shape{Text: text, Kind: "number"})
		assert.False(t, ok, text)
	}
	_, ok := knowledge.LocalMeaning(questions.Shape{Text: "When can you start?", Kind: "text"})
	assert.False(t, ok, "wording such as as soon as possible is never put in a text field from a date")
}

func TestCorpusOtherSavedInformation(t *testing.T) {
	p := basicProfile()
	p.ApplicationDefaults.Availability = "Two weeks after an offer"
	p.EducationDetails = []domain.EducationDetail{{EducationLevel: "Bachelor", Institution: "Example University", FieldOfStudy: "Nutrition"}}
	for _, tc := range []struct {
		field SnapField
		want  string
	}{
		{textField("f0", "Expected salary"), "90000"},
		{textField("f0", "Notice period"), "2 weeks"},
		{textField("f0", "Availability"), "Two weeks after an offer"},
		{textField("f0", "Field of study"), "Nutrition"},
		{SnapField{Ref: "f0", Type: SnapTypeSelect, Label: "Education Field of Study", Options: []string{"Law", "nutrition", "Voice"}, Required: true}, "nutrition"},
	} {
		model := &stubLLM{}
		got := interpretOne(t, &StepInterpreter{LLM: model}, makeSnap(tc.field), p)
		assert.Equal(t, tc.want, got.Value, tc.field.Label)
		assert.Zero(t, model.calls, tc.field.Label)
	}
	// Relocation is not a saved fact: it is never answered locally, and never
	// as No.
	model := &stubLLM{}
	relocation := sponsorshipSelect("Are you willing to relocate for this position?")
	got := interpretOne(t, &StepInterpreter{LLM: model}, makeSnap(relocation), p)
	assert.NotEqual(t, "No", got.Value)
	assert.Equal(t, 1, model.calls)
}

// An old review saved with a cut-down list of choices is repaired by the next
// application's capture, without dismissing it, and the question is now
// answered from the profile.
func TestOldTruncatedReviewIsRepairedByTheNextCapture(t *testing.T) {
	ctx := context.Background()
	db := openMappingDB(t)
	_, err := db.Exec("INSERT INTO users(id,email,password_hash) VALUES('candidate','upgrade@fixture.test','fixture')")
	require.NoError(t, err)
	cfg := config.NewStore(db)
	p := basicProfile()
	p.EducationDetails = []domain.EducationDetail{{Institution: "Example University", FieldOfStudy: "Computer Science"}}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	svc := applicationanswers.NewService(db, cfg)
	snap := fieldOfStudySnapshot()
	field := snap.Fields[0]

	old := reviewEncounterIdentity(nil, snap, field, p, true)
	old.ID, old.Status, old.Reason = "old", "required", domain.ApplicationAnswerUnverifiedReason
	old.Field = &domain.ApplicationAnswerField{Version: 1, Type: "select", Options: field.Options, Required: true, Truncated: true}
	_, err = svc.RecordEncounter(ctx, "candidate", old)
	require.NoError(t, err)
	page, err := svc.ListReviews(ctx, "candidate", "", "active", 20)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.True(t, page.Items[0].Field.Truncated, "the stuck review as saved before the upgrade")

	fresh := reviewEncounterIdentity(nil, snap, field, p, true)
	fresh.ID, fresh.Status, fresh.Reason = "fresh", "required", domain.ApplicationAnswerUnverifiedReason
	_, err = svc.RecordEncounter(ctx, "candidate", fresh)
	require.NoError(t, err)
	page, err = svc.ListReviews(ctx, "candidate", "", "active", 20)
	require.NoError(t, err)
	require.Len(t, page.Items, 1, "the same question stays one review")
	require.NotNil(t, page.Items[0].Field)
	assert.False(t, page.Items[0].Field.Truncated)
	assert.Len(t, page.Items[0].Field.Options, 40)
	assert.Equal(t, domain.ApplicationAnswerCategoryUnverified, page.Items[0].Category)

	model := &stubLLM{}
	got := interpretOne(t, &StepInterpreter{LLM: model}, snap, p)
	assert.Equal(t, "Computer Science", got.Value, "the profile answers the question the review was stuck on")
	assert.Zero(t, model.calls)
}
