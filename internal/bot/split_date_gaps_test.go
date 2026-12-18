package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/questions"
	"github.com/user/jobifai/internal/recovery"
)

var monthLabels = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

func numberOptions(first, last int) []formFieldOption {
	var out []formFieldOption
	for n := first; n <= last; n++ {
		out = append(out, formFieldOption{Value: strconv.Itoa(n), Label: strconv.Itoa(n)})
	}
	return out
}

func labelOptions(labels []string) []formFieldOption {
	out := make([]formFieldOption, len(labels))
	for i, label := range labels {
		out[i] = formFieldOption{Value: strconv.Itoa(i + 1), Label: label}
	}
	return out
}

// listSplitDate captures a split date of three dropdowns the way a scan does,
// so long day and year lists are compacted in the snapshot.
func listSplitDate(caption string, days, years []formFieldOption) StepSnapshot {
	return captureStepSnapshot([]formField{
		{Type: "select", ID: "day", Question: "Day", Group: caption, Required: true, Options: days},
		{Type: "select", ID: "month", Question: "Month", Group: caption, Required: true, Options: labelOptions(monthLabels)},
		{Type: "select", ID: "year", Question: "Year", Group: caption, Required: true, Options: years},
	}, nil, "seek", 0, "Application")
}

func TestSplitDateFullDayAndYearListsAreReadInFull(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := startDateProfile()
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	caption := "When could you start?"
	snap := listSplitDate(caption, numberOptions(1, 31), numberOptions(1950, 2040))
	day, year := snap.Fields[0], snap.Fields[2]
	require.True(t, day.Truncated, "compact capture keeps at most 20 choices")
	require.Len(t, day.Options, maxSnapOptions)
	require.Len(t, year.BrowserField.Options, 91)
	hash := day.OptionSetHash
	require.NotEmpty(t, hash)
	shape, ok := questionShape(day)
	require.True(t, ok, "a truncated list box still asks its caption's question")
	verifyByUsers(t, catalog, shape, startDate, nil)

	model := &stubLLM{}
	result, err := (&StepInterpreter{LLM: model, Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, snap, &p)
	require.NoError(t, err)
	require.False(t, result.Paused)
	assert.Zero(t, model.calls)
	for i, want := range []string{"5", "February", "2027"} {
		assert.Equal(t, SourceFact, result.Fields[i].Source, snap.Fields[i].Label)
		assert.Equal(t, want, result.Fields[i].Value, snap.Fields[i].Label)
	}
	assert.Equal(t, hash, snap.Fields[0].OptionSetHash, "the full option hash is unchanged")
	assert.Len(t, snap.Fields[0].Options, maxSnapOptions, "the stored snapshot stays compact")

	// A gap saved for a box keeps its complete list and stated width, so the
	// free recheck can apply the same rules.
	saved := reviewEncounterIdentity(nil, snap, snap.Fields[0], &p, true).Field
	require.NotNil(t, saved)
	assert.Len(t, saved.Options, 31)
	assert.False(t, saved.Truncated)
	assert.Equal(t, caption, saved.Group)
	typed := SnapField{Ref: "f0", Type: SnapTypeText, InputType: "text", Label: "Available from (DD/MM/YYYY)", DateFormat: "DD/MM/YYYY"}
	assert.Equal(t, "DD/MM/YYYY", reviewEncounterIdentity(nil, makeSnap(typed), typed, &p, true).Field.DateFormat)

	// After a partial fill the rescan shows a box with a value. Values are
	// never read back, so the rest of the date is not completed from facts.
	partial := listSplitDate(caption, numberOptions(1, 31), numberOptions(1950, 2040))
	partial.Fields[0].Filled = true
	for _, f := range partial.Fields[1:] {
		_, ok := knowledge.Resolve(ctx, "first", partial, f)
		assert.False(t, ok, "a partly filled date: %s", f.Label)
	}

	for name, s := range map[string]StepSnapshot{
		"a day list without the 31st":  listSplitDate(caption, numberOptions(1, 30), numberOptions(1950, 2040)),
		"a year list ending earlier":   listSplitDate(caption, numberOptions(1, 31), numberOptions(1950, 2026)),
		"a year list past the budget":  listSplitDate(caption, numberOptions(1, 31), numberOptions(1000, 1000+domain.MaxAnswerFieldOptions)),
		"a day list with a stray item": listSplitDate(caption, append(numberOptions(1, 31), formFieldOption{Value: "x", Label: "Other"}), numberOptions(1950, 2040)),
	} {
		for _, f := range s.Fields {
			_, ok := knowledge.Resolve(ctx, "first", s, f)
			assert.False(t, ok, "%s: %s", name, f.Label)
		}
	}
}

func splitDateFact(ref, value, date string) FieldResolution {
	return FieldResolution{Ref: ref, Source: SourceFact, Action: ActionFill, Value: value, factDate: date, factMeaning: "meaning"}
}

func TestSplitDateFactAnswersAreAllOrNone(t *testing.T) {
	group := "When could you start?"
	snap := splitDate(group, SnapField{Ref: "f1", Type: SnapTypeNumber, InputType: "numeric", Label: "Month", Group: group, Required: true})
	whole := StepInterpretation{Fields: []FieldResolution{splitDateFact("f0", "5", "2027-02-05"), splitDateFact("f1", "2", "2027-02-05"), splitDateFact("f2", "2027", "2027-02-05")}}
	requireWholeSplitDates(snap, &whole)
	for _, r := range whole.Fields {
		assert.Equal(t, SourceFact, r.Source)
	}
	for name, fields := range map[string][]FieldResolution{
		"a box answered another way": {splitDateFact("f0", "5", "2027-02-05"), {Ref: "f1", Source: SourceLLM, Action: ActionFill, Value: "2"}, splitDateFact("f2", "2027", "2027-02-05")},
		"a box left for review":      {splitDateFact("f0", "5", "2027-02-05"), {Ref: "f1", Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingMissingProfile}, splitDateFact("f2", "2027", "2027-02-05")},
		"two different dates":        {splitDateFact("f0", "5", "2027-02-05"), splitDateFact("f1", "3", "2027-03-05"), splitDateFact("f2", "2027", "2027-02-05")},
		"a box without a plan":       {splitDateFact("f0", "5", "2027-02-05"), splitDateFact("f2", "2027", "2027-02-05")},
	} {
		interp := StepInterpretation{Fields: append([]FieldResolution(nil), fields...)}
		requireWholeSplitDates(snap, &interp)
		for i, r := range interp.Fields {
			assert.NotEqual(t, SourceFact, r.Source, "%s: %s", name, r.Ref)
			if fields[i].Source == SourceFact {
				assert.Equal(t, PendingIncompleteDate, r.Reason, "%s: %s", name, r.Ref)
				assert.True(t, r.Pending, "%s: required boxes wait for review", name)
			}
		}
	}

	// The withdrawn boxes are a plain candidate request, counted on their own.
	withdrawn := FieldResolution{Ref: "f0", Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingIncompleteDate}
	assert.True(t, candidatePending(withdrawn))
	assert.False(t, technicalHoldPending(withdrawn))
	assert.Equal(t, "Jobifai could not fill every part of this date from your saved information; this application was deferred", answerReviewReason(withdrawn))
	outcome, reason := answerOutcome(withdrawn)
	assert.Equal(t, AnswerOutcomeAsked, outcome)
	assert.Equal(t, "incomplete_date", reason)
	optional := splitDate(group, SnapField{Ref: "f1", Type: SnapTypeNumber, InputType: "numeric", Label: "Month", Group: group})
	interp := StepInterpretation{Fields: []FieldResolution{splitDateFact("f0", "5", "2027-02-05"), splitDateFact("f2", "2027", "2027-02-05")}}
	requireWholeSplitDates(optional, &interp)
	assert.True(t, interp.Fields[0].Pending, "the day box is required")
	assert.True(t, optionalOmissionReason(PendingIncompleteDate), "an optional box may stay blank")
}

type splitDateFiller struct {
	stubFillerFn
	verifyErr map[string]error
	verified  []string
}

func (s *splitDateFiller) VerifyFilled(_ context.Context, f SnapField, _ string) error {
	s.verified = append(s.verified, f.Ref)
	return s.verifyErr[f.Ref]
}

func TestPartlyFilledSplitDateIsNeverReportedAsFilled(t *testing.T) {
	group := "When could you start?"
	snap := splitDate(group, SnapField{Ref: "f1", Type: SnapTypeNumber, InputType: "numeric", Label: "Month", Group: group, Required: true})
	snap.Fields = append(snap.Fields, SnapField{Ref: "f3", Type: SnapTypeText, InputType: "text", Label: "City", Required: true})
	interp := StepInterpretation{Fields: []FieldResolution{splitDateFact("f0", "5", "2027-02-05"), {Ref: "f3", Source: SourceProfile, Action: ActionFill, Value: "Sydney"}, splitDateFact("f1", "2", "2027-02-05"), splitDateFact("f2", "2027", "2027-02-05")}}
	run := func(fail string, verifyErr map[string]error) (StepExecResult, []string, []string, *splitDateFiller) {
		var attempted, recorded []string
		filler := &splitDateFiller{verifyErr: verifyErr, stubFillerFn: stubFillerFn{fillFn: func(_ context.Context, f SnapField, _ FieldResolution) FieldFillResult {
			attempted = append(attempted, f.Ref)
			if f.Ref == fail {
				return FieldFillResult{Err: errors.New("box rejected the value")}
			}
			return FieldFillResult{Filled: true}
		}}}
		se := NewStepExecutor(basicBounds(), noGuard())
		se.AfterFieldFill = func(_ context.Context, f SnapField, _ FieldResolution) error {
			recorded = append(recorded, f.Ref)
			return nil
		}
		result, _ := se.ExecuteStep(context.Background(), snap, interp, filler)
		return result, attempted, recorded, filler
	}

	result, attempted, recorded, filler := run("", nil)
	assert.Equal(t, []string{"f0", "f3", "f1", "f2"}, attempted)
	assert.Equal(t, []string{"f3", "f0", "f1", "f2"}, recorded, "date boxes are recorded only once the whole date is filled")
	assert.ElementsMatch(t, []string{"f0", "f1", "f2", "f3"}, result.FilledRefs)
	assert.Empty(t, result.FieldsFailed)
	assert.Equal(t, []string{"f0", "f1", "f2"}, filler.verified, "every box is checked again after the last one is set")

	result, attempted, recorded, _ = run("f1", nil)
	assert.Equal(t, StepOutcomeError, result.Outcome)
	assert.Equal(t, []string{"f0", "f3", "f1", "f1"}, attempted, "the month is retried as usual; the year is not filled once it failed")
	assert.Equal(t, []string{"f3"}, recorded, "the filled day is not recorded as an answer")
	assert.Equal(t, []string{"f3"}, result.FilledRefs)
	assert.ElementsMatch(t, []string{"f0", "f1", "f2"}, result.FieldsFailed, "the whole date failed")
	assert.ErrorContains(t, result.Err, "only partly filled")

	result, _, recorded, _ = run("", map[string]error{"f0": errors.New("cleared")})
	assert.Equal(t, StepOutcomeError, result.Outcome)
	assert.Equal(t, []string{"f3"}, recorded, "a box cleared by a later fill fails the date")
	assert.ElementsMatch(t, []string{"f0", "f1", "f2"}, result.FieldsFailed)
	assert.NotContains(t, result.FilledRefs, "f0")

	// A filler that cannot check its controls again fills no box of the date.
	var attemptedPlain []string
	plain := &stubFillerFn{fillFn: func(_ context.Context, f SnapField, _ FieldResolution) FieldFillResult {
		attemptedPlain = append(attemptedPlain, f.Ref)
		return FieldFillResult{Filled: true}
	}}
	result, _ = NewStepExecutor(basicBounds(), noGuard()).ExecuteStep(context.Background(), snap, interp, plain)
	assert.Equal(t, []string{"f3"}, attemptedPlain)
	assert.ElementsMatch(t, []string{"f0", "f1", "f2"}, result.FieldsFailed)
	assert.Equal(t, []string{"f3"}, result.FilledRefs)
}

// Controls found by form structure recovery are checked again with the same
// read-only check their own fill ends with, so they can be verified as a group.
func TestRecoveredControlsAreCheckedAgainAfterFilling(t *testing.T) {
	page := rodTestPage(t, richFormMarkup("first", "Full name"))
	a, _ := recoverFixtureForm(t, page, &recovery.MemoryStore{}, &formStructureFixtureModel{})
	require.Len(t, a.fields, 1)
	snap := captureStepSnapshot(a.fields, nil, "linkedin", 0, "")
	field := snap.Fields[0]
	require.NotNil(t, field.BrowserField.Recovered)
	filler := &linkedInRodFiller{page: page}
	require.True(t, fillRecoveredFormControl(context.Background(), page, field, "Jane Smith", basicProfile()).Filled)
	assert.NoError(t, filler.VerifyFilled(context.Background(), field, "Jane Smith"))
	_, err := page.Eval(`()=>{document.getElementById('first').textContent='';}`)
	require.NoError(t, err)
	assert.Error(t, filler.VerifyFilled(context.Background(), field, "Jane Smith"), "a recovered control that was cleared fails the check")
}

const splitDateListMarkup = `<html><body><form data-testid="quick-apply-form"><fieldset><legend>When could you start?</legend>
 <label for="sd">Day</label><select id="sd"></select>
 <label for="sm">Month</label><select id="sm"></select>
 <label for="sy">Year</label><select id="sy"></select>
</fieldset></form><script>
const add=(id,labels)=>{const el=document.getElementById(id);el.add(new Option('Select',''));labels.forEach((l,i)=>el.add(new Option(l,String(i+1))));};
add('sd',Array.from({length:31},(_,i)=>String(i+1)));
add('sm',['January','February','March','April','May','June','July','August','September','October','November','December']);
add('sy',Array.from({length:91},(_,i)=>String(1950+i)));
%s
</script></body></html>`

func TestSplitDateIsCheckedAgainAfterEveryBoxIsSet(t *testing.T) {
	markup := splitDateListMarkup
	for _, tc := range []struct {
		name, script string
		kept         bool
	}{
		{"stable", ``, true},
		{"year resets the day", `document.getElementById('sy').addEventListener('change',()=>{document.getElementById('sd').value='';});`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := adaptiveControlTestPage(t, strings.Replace(markup, "%s", tc.script, 1))
			b := newTestBot(t)
			fields, _, err := b.scanAdaptiveStep(context.Background(), page)
			require.NoError(t, err)
			snap := captureStepSnapshot(fields, nil, "seek", 0, "Application")
			require.Len(t, snap.Fields, 3)
			require.True(t, snap.Fields[0].Truncated)
			_, ok := dateSiblings(snap, snap.Fields[0])
			require.True(t, ok)
			format, ok := datePartFormat(snap.Fields[2], "year")
			require.True(t, ok, "the full year list is read")
			assert.Equal(t, "YYYY", format)
			filler := &seekRodFiller{page: page, bot: b}
			values := []string{"30", "June", "2028"}
			for i, f := range snap.Fields {
				result := filler.Fill(context.Background(), f, FieldResolution{Ref: f.Ref, Action: ActionFill, Value: values[i]})
				require.True(t, result.Filled, f.Label)
			}
			err = filler.VerifyFilled(context.Background(), snap.Fields[0], values[0])
			if tc.kept {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err, "the day no longer shows the requested value")
			}
			assert.NoError(t, filler.VerifyFilled(context.Background(), snap.Fields[2], "2028"))
			assert.Error(t, filler.VerifyFilled(context.Background(), snap.Fields[2], "2029"))
		})
	}
}

func TestCheckboxGroupAccessibleNameComesOnlyFromItsOwner(t *testing.T) {
	snap := scanAdapterFixture(t, `
<fieldset role="group" aria-label="Which shifts can you work?"><legend>Which shifts can you work?</legend>
 <label><input type="checkbox" name="shifts" value="day">Day shifts</label>
 <label><input type="checkbox" name="shifts" value="night">Night shifts</label>
</fieldset>
<fieldset aria-labelledby="other-caption"><legend>Which languages do you speak?</legend>
 <span id="other-caption">Preferred contact method</span>
 <label><input type="checkbox" name="langs" value="en">English</label>
 <label><input type="checkbox" name="langs" value="fr">French</label>
</fieldset>
<div><p>Which regions would you travel to?</p>
 <label><input type="checkbox" name="regions" value="n" aria-label="North">North</label>
 <label><input type="checkbox" name="regions" value="s">South</label>
</div>`)
	byLabel := map[string]SnapField{}
	for _, f := range snap.Fields {
		byLabel[f.Label] = f
	}
	shifts := byLabel["Which shifts can you work?"]
	require.Equal(t, SnapTypeCheckbox, shifts.Type)
	assert.Equal(t, "Which shifts can you work?", shifts.AccessibleName)
	assert.Equal(t, "group", shifts.AccessibleRole)
	assert.True(t, accessibleIdentityAgrees(shifts))
	langs := byLabel["Which languages do you speak?"]
	assert.Equal(t, "Preferred contact method", langs.AccessibleName)
	assert.False(t, accessibleIdentityAgrees(langs), "a group name that disagrees with the caption blocks fact answers")
	regions := byLabel["Which regions would you travel to?"]
	assert.Empty(t, regions.AccessibleName, "an option's own name never names the group")
	assert.True(t, accessibleIdentityAgrees(regions), "absent metadata is not a disagreement")
}

func TestDottedSalaryBandsAreNeverAnsweredFromFacts(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := *basicProfile()
	low, high := 100000.0, 110000.0
	p.ApplicationDefaults.SalaryRange = &domain.ApplicationSalaryRange{Minimum: &low, Maximum: &high, Currency: "EUR", PayPeriod: "year", Basis: "base"}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	req := answerkit.Requirement{Concept: "salary", Kind: "fact", Qualifiers: map[string]string{"currency": "EUR", "pay_period": "year", "basis": "base"}}
	field := SnapField{Ref: "f0", Type: SnapTypeSelect, Label: "Expected annual base salary (EUR)", Options: []string{"Under €100.000", "€100.000 - €119.999", "€120.000+"}, Required: true}
	for _, user := range []string{"second", "third"} {
		knowledge.Learn(ctx, user, nil, field, req)
	}
	shape, _ := questionShape(field)
	_, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "dotted amounts are not learned")

	// A meaning stored before the rule, reading "€100.000" as 100 and so on,
	// must not answer either. Here it is stored as a plausible reading.
	hundred, below, top := 100000.0, 119999.0, 120000.0
	zero := 0.0
	band := func(label string, i answerkit.Interval) questions.OptionMeaning {
		return questions.OptionMeaning{Label: label, Meaning: answerkit.Value{Kind: answerkit.Range, Unit: "EUR", Bounds: &i}}
	}
	legacy := []questions.OptionMeaning{
		band("Under €100.000", answerkit.Interval{Minimum: &zero, Maximum: &hundred, MaxExclusive: true}),
		band("€100.000 - €119.999", answerkit.Interval{Minimum: &hundred, Maximum: &below}),
		band("€120.000+", answerkit.Interval{Minimum: &top}),
	}
	require.ErrorIs(t, catalog.RecordVerified(ctx, "first", shape, req, legacy, nil), questions.ErrNotShareable)
	shapeJSON, err := json.Marshal(questions.Normalize(shape))
	require.NoError(t, err)
	reqJSON, err := json.Marshal(req)
	require.NoError(t, err)
	optsJSON, err := json.Marshal(legacy)
	require.NoError(t, err)
	_, err = catalog.DB.Exec("INSERT INTO question_meanings(signature,shape_json,requirement_json,options_json,state) VALUES(?,?,?,?, 'verified')", questions.Signature(shape), string(shapeJSON), string(reqJSON), string(optsJSON))
	require.NoError(t, err)
	_, ok, err = catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	require.True(t, ok)
	model := &stubLLM{}
	result, err := (&StepInterpreter{LLM: model, Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, makeSnap(field), &p)
	require.NoError(t, err)
	require.Len(t, result.Fields, 1)
	assert.NotEqual(t, SourceFact, result.Fields[0].Source, "the current labels are read again and refused")
}

// stayingSeekFiller fills and re-reads controls like the SEEK filler, reports
// navigation without leaving the page, and never submits.
type stayingSeekFiller struct{ *seekRodFiller }

func (stayingSeekFiller) NavigateNext(context.Context) (bool, error)  { return true, nil }
func (stayingSeekFiller) IsSubmitReady(context.Context) (bool, error) { return false, nil }
func (stayingSeekFiller) ClickSubmit(context.Context) error {
	return errors.New("no submit in fixtures")
}

func TestSplitDateWithLongListsIsAnsweredFilledAndVerifiedOffline(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		filled       bool
	}{
		{"stable", ``, true},
		{"year resets the day", `document.getElementById('sy').addEventListener('change',()=>{document.getElementById('sd').value='';});`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, cfg, knowledge, catalog := knowledgeFixture(t)
			ctx := context.Background()
			p := startDateProfile()
			require.NoError(t, cfg.Set("first", "resume_profile", p))
			page := adaptiveControlTestPage(t, strings.Replace(splitDateListMarkup, "%s", tc.script, 1))
			b := newTestBot(t)
			fields, _, err := b.scanAdaptiveStep(ctx, page)
			require.NoError(t, err)
			snap := captureStepSnapshot(fields, nil, "seek", 0, "Application")
			require.Len(t, snap.Fields, 3)
			shape, ok := questionShape(snap.Fields[0])
			require.True(t, ok)
			verifyByUsers(t, catalog, shape, startDate, nil)
			interp, err := (&StepInterpreter{LLM: &stubLLM{}, Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, snap, &p)
			require.NoError(t, err)
			require.False(t, interp.Paused)
			for _, r := range interp.Fields {
				require.Equal(t, SourceFact, r.Source)
			}
			var recorded []string
			se := NewStepExecutor(basicBounds(), noGuard())
			se.AfterFieldFill = func(_ context.Context, f SnapField, _ FieldResolution) error {
				recorded = append(recorded, f.Ref)
				return nil
			}
			result, err := se.ExecuteStep(ctx, snap, interp, stayingSeekFiller{&seekRodFiller{page: page, bot: b}})
			got, evalErr := page.Eval(`()=>['sd','sm','sy'].map(id=>document.getElementById(id).value).join('|')`)
			require.NoError(t, evalErr)
			if tc.filled {
				require.NoError(t, err)
				assert.Equal(t, "5|2|78", got.Value.String(), "option values are positions in the lists")
				assert.ElementsMatch(t, []string{"f0", "f1", "f2"}, result.FilledRefs)
				assert.Len(t, recorded, 3)
				return
			}
			require.Error(t, err)
			assert.Equal(t, "|2|78", got.Value.String(), "the boxes are left as the page set them, never rolled back")
			assert.Empty(t, result.FilledRefs)
			assert.Empty(t, recorded, "no box of a date the page changed is recorded as answered")
			assert.ElementsMatch(t, []string{"f0", "f1", "f2"}, result.FieldsFailed)
		})
	}
}
