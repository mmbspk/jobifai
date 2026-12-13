package bot

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
)

func startDateProfile() domain.ResumeProfile {
	p := *basicProfile()
	p.ApplicationDefaults.EarliestStartDate = "2027-02-05"
	return p
}

var startDate = answerkit.Requirement{Concept: "start_date", Kind: "fact"}

func TestCaptureDateFormatReadsOnlyExplicitRepresentations(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field formField
		want  string
	}{
		{"native", formField{Type: "text", InputType: "date", NativeType: "date", Question: "Start (DD/MM/YYYY)"}, answerkit.ISODateFormat},
		{"label", formField{Type: "text", InputType: "text", Question: "Available from (DD/MM/YYYY)"}, "DD/MM/YYYY"},
		{"placeholder", formField{Type: "text", InputType: "text", Question: "Available from", Placeholder: "mm-dd-yyyy"}, "MM-DD-YYYY"},
		{"same format twice", formField{Type: "text", InputType: "text", Question: "Available from (dd/mm/yyyy)", Placeholder: "DD/MM/YYYY"}, "DD/MM/YYYY"},
		{"conflicting formats", formField{Type: "text", InputType: "text", Question: "Available from (DD/MM/YYYY)", Placeholder: "MM/DD/YYYY"}, dateFormatUnknown},
		{"foreign tokens", formField{Type: "text", InputType: "text", Question: "Date de début (jj/mm/aaaa)"}, dateFormatUnknown},
		{"two-digit year", formField{Type: "text", InputType: "text", Question: "Start", Placeholder: "DD/MM/YY"}, dateFormatUnknown},
		{"month precision", formField{Type: "text", InputType: "text", Question: "Visa expiry (MM/YYYY)"}, dateFormatUnknown},
		{"calendar without format", formField{Type: "text", InputType: "text", Question: "Available from", DatePicker: true}, dateFormatUnknown},
		{"example only", formField{Type: "text", InputType: "text", Question: "Available from", Placeholder: "e.g. 03/04/2027", DatePicker: true}, dateFormatUnknown},
		{"native month", formField{Type: "text", InputType: "month", NativeType: "month", Question: "Start month"}, dateFormatUnknown},
		{"plain text", formField{Type: "text", InputType: "text", Question: "Gender (m/f/x) or y/n"}, ""},
		{"day box", formField{Type: "text", InputType: "text", Question: "Day", Placeholder: "DD", DatePicker: true}, "DD"},
		{"textarea", formField{Type: "text", InputType: "textarea", Question: "Dates (DD/MM/YYYY)"}, ""},
	} {
		assert.Equal(t, tc.want, captureDateFormat(tc.field), tc.name)
	}
}

func TestDatePartListsMustOfferEveryExpectedValue(t *testing.T) {
	months := []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
	short := []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	numbers := []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"}
	padded := []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12"}
	for _, tc := range []struct {
		options []string
		part    string
		want    string
	}{
		{months, "month", "MMMM"},
		{short, "month", "MMM"},
		{numbers, "month", "M"},
		{padded, "month", "MM"},
		{[]string{"2026", "2027", "2028"}, "year", "YYYY"},
	} {
		got, ok := datePartOptionFormat(tc.options, tc.part)
		assert.True(t, ok, tc.want)
		assert.Equal(t, tc.want, got)
	}
	for _, options := range [][]string{months[:11], append(append([]string(nil), months[:11]...), "Sept"), {"01", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"}, {"Janvier"}} {
		_, ok := datePartOptionFormat(options, "month")
		assert.False(t, ok, options)
	}
	_, ok := datePartOptionFormat([]string{"26", "27"}, "year")
	assert.False(t, ok, "two-digit years are not exact")
}

func TestAccessibleNameAndRoleMustAgreeWithTheCaption(t *testing.T) {
	field := SnapField{Type: SnapTypeText, InputType: "text", Label: "When can you start? *"}
	assert.True(t, accessibleIdentityAgrees(field), "no ARIA information is no disagreement")
	field.AccessibleName = "When can you start"
	assert.True(t, accessibleIdentityAgrees(field))
	field.AccessibleName = "When can you start? For example 27 3 2027"
	assert.True(t, accessibleIdentityAgrees(field), "a hint added to the name keeps the caption")
	field.AccessibleName = "Date of birth"
	assert.False(t, accessibleIdentityAgrees(field))
	field.AccessibleName = ""
	field.AccessibleRole = "textbox"
	assert.True(t, accessibleIdentityAgrees(field))
	for _, role := range []string{"combobox", "checkbox", "button", "presentation"} {
		field.AccessibleRole = role
		assert.False(t, accessibleIdentityAgrees(field), role)
	}
	choice := SnapField{Type: SnapTypeSelect, Label: "Shift", AccessibleRole: "radiogroup"}
	assert.False(t, accessibleIdentityAgrees(choice))
	choice.AccessibleRole = "combobox"
	assert.True(t, accessibleIdentityAgrees(choice))
}

func TestDateControlsAreFilledInTheirExactFormat(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := startDateProfile()
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	native := SnapField{Ref: "f0", Type: SnapTypeText, InputType: "date", Label: "When could you start?", Required: true, DateFormat: answerkit.ISODateFormat}
	typed := SnapField{Ref: "f0", Type: SnapTypeText, InputType: "text", Label: "When could you start? (DD/MM/YYYY)", Required: true, DateFormat: "DD/MM/YYYY"}
	for _, field := range []SnapField{native, typed} {
		shape, ok := questionShape(field)
		require.True(t, ok)
		verifyByUsers(t, catalog, shape, startDate, nil)
	}
	got, ok := knowledge.Resolve(ctx, "first", makeSnap(native), native)
	require.True(t, ok)
	assert.Equal(t, "2027-02-05", got.Value)
	got, ok = knowledge.Resolve(ctx, "first", makeSnap(typed), typed)
	require.True(t, ok)
	assert.Equal(t, "05/02/2027", got.Value)
	model := &stubLLM{}
	result, err := (&StepInterpreter{LLM: model, Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, makeSnap(typed), &p)
	require.NoError(t, err)
	require.Len(t, result.Fields, 1)
	assert.Equal(t, SourceFact, result.Fields[0].Source)
	assert.Equal(t, "05/02/2027", result.Fields[0].Value)
	assert.Zero(t, model.calls)

	for name, field := range map[string]SnapField{
		"unknown format":       func() SnapField { f := typed; f.DateFormat = dateFormatUnknown; return f }(),
		"earliest after fact":  func() SnapField { f := native; f.MinValue = "2027-03-01"; return f }(),
		"latest before fact":   func() SnapField { f := native; f.MaxValue = "2027-01-31"; return f }(),
		"unreadable bound":     func() SnapField { f := native; f.MinValue = "next week"; return f }(),
		"weekly step":          func() SnapField { f := native; f.StepValue = "7"; return f }(),
		"unreadable step":      func() SnapField { f := native; f.StepValue = "weekly"; return f }(),
		"pattern":              func() SnapField { f := typed; f.Pattern = `\d{2}/\d{2}/\d{4}`; return f }(),
		"accessible name":      func() SnapField { f := native; f.AccessibleName = "Visa expiry date"; return f }(),
		"accessible role":      func() SnapField { f := native; f.AccessibleRole = "combobox"; return f }(),
		"employer rejected it": func() SnapField { f := native; f.ValidationErr = "Enter a valid date"; return f }(),
	} {
		_, ok := knowledge.Resolve(ctx, "first", makeSnap(field), field)
		assert.False(t, ok, name)
	}
	inside := native
	inside.MinValue, inside.MaxValue, inside.StepValue = "2027-02-05", "2027-12-31", "1"
	got, ok = knowledge.Resolve(ctx, "first", makeSnap(inside), inside)
	require.True(t, ok, "inclusive bounds and a daily step accept the date")
	assert.Equal(t, "2027-02-05", got.Value)
	p.ApplicationDefaults.EarliestStartDate = "As soon as possible"
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(typed), typed)
	assert.False(t, ok, "wording that is not an exact date never fills a date control")
}

func TestVisaExpiryFillsADateControl(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := *basicProfile()
	p.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{{Country: "Australia", Status: "Temporary visa", VisaExpiryDate: "2028-06-30"}}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	field := SnapField{Ref: "f0", Type: SnapTypeText, InputType: "text", Label: "When does your visa expire? (MM/DD/YYYY)", Required: true, DateFormat: "MM/DD/YYYY", JobLocation: "Perth, Western Australia, Australia"}
	shape, ok := questionShape(field)
	require.True(t, ok)
	verifyByUsers(t, catalog, shape, answerkit.Requirement{Concept: "work_rights.visa_expiry", Kind: "fact", Qualifiers: map[string]string{"country": "@job.country"}}, nil)
	got, ok := knowledge.Resolve(ctx, "first", makeSnap(field), field)
	require.True(t, ok)
	assert.Equal(t, "06/30/2028", got.Value)
}

func splitDate(group string, month SnapField) StepSnapshot {
	return makeSnap(
		SnapField{Ref: "f0", Type: SnapTypeNumber, InputType: "numeric", Label: "Day", Group: group, Required: true},
		month,
		SnapField{Ref: "f2", Type: SnapTypeNumber, InputType: "numeric", Label: "Year", Group: group, Required: true},
	)
}

func TestSplitDateBoxesShareOneMeaningAndFillOnlyTogether(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := startDateProfile()
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	group := "When could you start?"
	month := SnapField{Ref: "f1", Type: SnapTypeSelect, Label: "Month", Group: group, Required: true, Options: []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}}
	snap := splitDate(group, month)
	shape, ok := questionShape(snap.Fields[0])
	require.True(t, ok)
	assert.Equal(t, group, shape.Text, "a box is asked by its caption, never as \"Day\" alone")
	for _, f := range snap.Fields {
		other, ok := questionShape(f)
		require.True(t, ok)
		assert.Equal(t, shape, other)
	}
	verifyByUsers(t, catalog, shape, startDate, nil)
	for i, want := range []string{"5", "February", "2027"} {
		got, ok := knowledge.Resolve(ctx, "first", snap, snap.Fields[i])
		require.True(t, ok, snap.Fields[i].Label)
		assert.Equal(t, want, got.Value)
	}
	model := &stubLLM{}
	result, err := (&StepInterpreter{LLM: model, Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, snap, &p)
	require.NoError(t, err)
	require.Len(t, result.Fields, 3)
	for i, want := range []string{"5", "February", "2027"} {
		assert.Equal(t, SourceFact, result.Fields[i].Source)
		assert.Equal(t, want, result.Fields[i].Value)
	}
	assert.Zero(t, model.calls)

	// Any box that cannot show the date stops all three.
	numericMonths := month
	numericMonths.Options = []string{"01", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"}
	missingYear := splitDate(group, month)
	missingYear.Fields[2] = SnapField{Ref: "f2", Type: SnapTypeSelect, Label: "Year", Group: group, Options: []string{"2025", "2026"}}
	textDay := splitDate(group, month)
	textDay.Fields[0].Type, textDay.Fields[0].InputType = SnapTypeText, "text"
	paddedDay := splitDate(group, month)
	paddedDay.Fields[0].Type, paddedDay.Fields[0].InputType, paddedDay.Fields[0].DateFormat = SnapTypeText, "text", "DD"
	twoDays := splitDate(group, month)
	twoDays.Fields = append(twoDays.Fields, SnapField{Ref: "f3", Type: SnapTypeNumber, InputType: "numeric", Label: "Day", Group: group})
	noYear := splitDate(group, month)
	noYear.Fields = noYear.Fields[:2]
	mislabelled := splitDate(group, month)
	mislabelled.Fields[2].AccessibleName = "Month"
	for name, s := range map[string]StepSnapshot{"ambiguous month list": splitDate(group, numericMonths), "year not offered": missingYear, "day width unknown": textDay, "two day boxes": twoDays, "no year box": noYear, "year box named differently": mislabelled} {
		_, ok := knowledge.Resolve(ctx, "first", s, s.Fields[1])
		assert.False(t, ok, name)
	}
	got, ok := knowledge.Resolve(ctx, "first", paddedDay, paddedDay.Fields[0])
	require.True(t, ok, "a day box that states its width")
	assert.Equal(t, "05", got.Value)
	uncaptioned := SnapField{Ref: "f0", Type: SnapTypeNumber, InputType: "numeric", Label: "Day"}
	_, ok = questionShape(uncaptioned)
	assert.False(t, ok, "a box without a caption has no question")
}

func TestRichTextEditorsTakeOnlyOnePlainFactLine(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := *basicProfile()
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	editor := SnapField{Ref: "f0", Type: SnapTypeText, InputType: "contenteditable", Label: "Which city do you live in?", Required: true, AccessibleRole: "textbox"}
	shape, ok := questionShape(editor)
	require.True(t, ok)
	assert.Equal(t, answerkit.TextareaControl, shape.Kind)
	verifyByUsers(t, catalog, shape, answerkit.Requirement{Concept: "contact.city", Kind: "fact"}, nil)
	got, ok := knowledge.Resolve(ctx, "first", makeSnap(editor), editor)
	require.True(t, ok)
	assert.Equal(t, "Sydney", got.Value)

	p.PersonalInformation.City = "Sydney\nNew South Wales"
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(editor), editor)
	assert.False(t, ok, "several lines cannot be checked as the editor's visible text")

	written := SnapField{Ref: "f0", Type: SnapTypeTextarea, InputType: "textarea", Label: "Which city do you live in?", Required: true}
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(written), written)
	assert.False(t, ok, "written responses stay composition")
	combobox := editor
	combobox.AccessibleRole = "combobox"
	p.PersonalInformation.City = "Sydney"
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(combobox), combobox)
	assert.False(t, ok, "a role of another control kind is a disagreement")
}

func TestDateFormatRejectsISOValuesFromOtherPaths(t *testing.T) {
	typed := SnapField{Type: SnapTypeText, InputType: "text", Label: "Available from (DD/MM/YYYY)", DateFormat: "DD/MM/YYYY"}
	assert.False(t, bindingValueCompatible(typed, "application_defaults.earliest_start_date", "2027-02-05"))
	assert.True(t, bindingValueCompatible(typed, "application_defaults.earliest_start_date", "05/02/2027"))
	native := typed
	native.InputType, native.DateFormat = "date", answerkit.ISODateFormat
	assert.True(t, bindingValueCompatible(native, "application_defaults.earliest_start_date", "2027-02-05"))
}

func TestSplitDateBoxesKeepTheirOwnLimits(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := startDateProfile()
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	group := "When could you start?"
	month := SnapField{Ref: "f1", Type: SnapTypeNumber, InputType: "numeric", Label: "Month", Group: group, Required: true}
	shape, ok := questionShape(month)
	require.True(t, ok)
	verifyByUsers(t, catalog, shape, startDate, nil)
	constrained := func(edit func(day, year *SnapField)) StepSnapshot {
		s := splitDate(group, month)
		edit(&s.Fields[0], &s.Fields[2])
		return s
	}
	for name, s := range map[string]StepSnapshot{
		"two-character year box": constrained(func(_, year *SnapField) { year.MaxChars = 2 }),
		"day box with a pattern": constrained(func(day, _ *SnapField) { day.Pattern = `[0-9]{2}` }),
		"year range excludes it": constrained(func(_, year *SnapField) { year.MinValue, year.MaxValue = "1950", "2026" }),
		"unreadable year bound":  constrained(func(_, year *SnapField) { year.MinValue = "this year" }),
		"year step excludes it":  constrained(func(_, year *SnapField) { year.MinValue, year.StepValue = "2026", "2" }),
	} {
		for _, f := range s.Fields {
			_, ok := knowledge.Resolve(ctx, "first", s, f)
			assert.False(t, ok, "%s: %s", name, f.Label)
		}
	}
	allowed := constrained(func(day, year *SnapField) {
		day.MaxChars, day.MinValue, day.MaxValue, day.StepValue = 2, "1", "31", "1"
		year.MaxChars, year.MinValue, year.MaxValue = 4, "2026", "2030"
	})
	for i, want := range []string{"5", "2", "2027"} {
		got, ok := knowledge.Resolve(ctx, "first", allowed, allowed.Fields[i])
		require.True(t, ok, allowed.Fields[i].Label)
		assert.Equal(t, want, got.Value)
	}
}
