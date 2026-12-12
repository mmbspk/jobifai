package bot

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/recovery"
)

func scanAdapterFixture(t *testing.T, markup string) StepSnapshot {
	t.Helper()
	page := adaptiveControlTestPage(t, `<html><body><form data-testid="quick-apply-form">`+markup+`</form></body></html>`)
	return captureStepSnapshot(evalScanFields(t, page), nil, "seek", 0, "Application")
}

func TestScanCapturesDateRepresentationAndAccessibleIdentity(t *testing.T) {
	snap := scanAdapterFixture(t, `
<label for="native">When could you start?</label><input id="native" type="date" min="2027-01-01">
<label for="typed">Visa expiry (DD/MM/YYYY)</label><input id="typed">
<label for="picker">Available from</label><input id="picker" class="react-datepicker__input" placeholder="Select a date">
<label for="named">When could you start?</label><input id="named" aria-label="Date of birth">
<fieldset><legend>When could you start?</legend>
 <label for="start-date-day">Day</label><input id="start-date-day" inputmode="numeric" placeholder="DD">
 <label for="start-date-month">Month</label><input id="start-date-month" inputmode="numeric">
 <label for="start-date-year">Year</label><input id="start-date-year" inputmode="numeric">
</fieldset>`)
	byID := map[string]SnapField{}
	for _, f := range snap.Fields {
		byID[f.ControlID] = f
	}
	assert.Equal(t, answerkit.ISODateFormat, byID["native"].DateFormat)
	assert.Equal(t, "2027-01-01", byID["native"].MinValue)
	assert.Equal(t, "DD/MM/YYYY", byID["typed"].DateFormat)
	assert.Equal(t, dateFormatUnknown, byID["picker"].DateFormat, "a calendar input without an explicit format")
	assert.Equal(t, "Date of birth", byID["named"].AccessibleName)
	assert.False(t, accessibleIdentityAgrees(byID["named"]))
	assert.True(t, accessibleIdentityAgrees(byID["typed"]))
	day := byID["start-date-day"]
	assert.Equal(t, "When could you start?", day.Group)
	assert.Equal(t, "DD", day.DateFormat, "a day box states only its own width")
	assert.Empty(t, byID["start-date-month"].DateFormat, "split boxes are not calendar inputs")
	_, ok := dateSiblings(snap, day)
	assert.True(t, ok)
}

func TestDateFillMustSurviveThePickerSettling(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		filled       bool
	}{
		{"stable", ``, true},
		{"reformatted", `<script>document.getElementById('typed').addEventListener('change',e=>setTimeout(()=>{e.target.value='2027-02-05';},50));</script>`, false},
		{"cleared", `<script>document.getElementById('typed').addEventListener('blur',e=>setTimeout(()=>{e.target.value='';},50));</script>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := adaptiveControlTestPage(t, `<html><body><form data-testid="quick-apply-form"><label for="typed">Available from (DD/MM/YYYY)</label><input id="typed"></form>`+tc.script+`</body></html>`)
			b := newTestBot(t)
			fields, _, err := b.scanAdaptiveStep(context.Background(), page)
			require.NoError(t, err)
			snap := captureStepSnapshot(fields, nil, "seek", 0, "Application")
			require.Len(t, snap.Fields, 1)
			require.Equal(t, "DD/MM/YYYY", snap.Fields[0].DateFormat)
			result := (&seekRodFiller{page: page, bot: b}).Fill(context.Background(), snap.Fields[0], FieldResolution{Ref: "f0", Action: ActionFill, Value: "05/02/2027"})
			assert.Equal(t, tc.filled, result.Filled)
			if !tc.filled {
				assert.Error(t, result.Err)
			}
		})
	}
}

func TestNativeDateAndSplitBoxesAreFilled(t *testing.T) {
	page := adaptiveControlTestPage(t, `<html><body><form data-testid="quick-apply-form">
<label for="native">When could you start?</label><input id="native" type="date" min="2027-01-01">
<fieldset><legend>When does your visa expire?</legend>
 <label for="vd">Day</label><input id="vd" inputmode="numeric">
 <label for="vm">Month</label><select id="vm"><option value="">Choose</option><option value="1">January</option><option value="2">February</option><option value="3">March</option><option value="4">April</option><option value="5">May</option><option value="6">June</option><option value="7">July</option><option value="8">August</option><option value="9">September</option><option value="10">October</option><option value="11">November</option><option value="12">December</option></select>
 <label for="vy">Year</label><input id="vy" inputmode="numeric">
</fieldset></form></body></html>`)
	b := newTestBot(t)
	fields, _, err := b.scanAdaptiveStep(context.Background(), page)
	require.NoError(t, err)
	snap := captureStepSnapshot(fields, nil, "seek", 0, "Application")
	values := map[string]string{"native": "2027-02-05", "vd": "30", "vm": "June", "vy": "2028"}
	for _, f := range snap.Fields {
		value, ok := values[f.ControlID]
		require.True(t, ok, f.ControlID)
		result := (&seekRodFiller{page: page, bot: b}).Fill(context.Background(), f, FieldResolution{Ref: f.Ref, Action: ActionFill, Value: value})
		require.NoError(t, result.Err, f.ControlID)
		require.True(t, result.Filled, f.ControlID)
	}
	got, err := page.Eval(`()=>['native','vd','vm','vy'].map(id=>document.getElementById(id).value).join('|')`)
	require.NoError(t, err)
	assert.Equal(t, "2027-02-05|30|6|2028", got.Value.String())
	var outside SnapField
	for _, f := range snap.Fields {
		if f.ControlID == "native" {
			outside = f
		}
	}
	result := (&seekRodFiller{page: page, bot: b}).Fill(context.Background(), outside, FieldResolution{Ref: outside.Ref, Action: ActionFill, Value: "2026-12-01"})
	assert.False(t, result.Filled, "the browser's own minimum is checked after filling")
}

func TestRichTextFillIsCheckedAsTheEditorsVisibleText(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		filled       bool
	}{
		{"plain editor", ``, true},
		{"hidden text", `<script>document.getElementById('city').addEventListener('input',e=>{const text=e.target.textContent;e.target.innerHTML='';const span=document.createElement('span');span.style.display='none';span.textContent=text;e.target.append(span);});</script>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := rodTestPage(t, `<form data-testid="quick-apply-form"><label id="caption-city">Which city do you live in?</label><div id="city" role="textbox" contenteditable="true" aria-labelledby="caption-city" aria-required="true" style="width:300px;min-height:40px;border:1px solid black"></div></form>`+tc.script)
			a, _ := recoverFixtureForm(t, page, &recovery.MemoryStore{}, &formStructureFixtureModel{})
			require.Len(t, a.fields, 1)
			snap := captureStepSnapshot(a.fields, nil, "linkedin", 0, "")
			field := snap.Fields[0]
			assert.Equal(t, "contenteditable", field.InputType)
			assert.Equal(t, "textbox", field.AccessibleRole)
			assert.True(t, accessibleIdentityAgrees(field))
			fill := fillRecoveredFormControl(context.Background(), page, field, "Sydney", basicProfile())
			assert.Equal(t, tc.filled, fill.Filled)
			text, err := page.Eval(`()=>document.getElementById('city').textContent`)
			require.NoError(t, err)
			assert.Equal(t, "Sydney", text.Value.String(), "only the visible text tells the cases apart")
		})
	}
}
