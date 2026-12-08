package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-rod/rod"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

type formStructureFixtureModel struct {
	calls       atomic.Int32
	verifyCalls atomic.Int32
	reject      bool
	omitLast    bool
	failure     error
}

func (m *formStructureFixtureModel) Propose(_ context.Context, _ recovery.Request, s recovery.Snapshot) (recovery.Plan, error) {
	m.calls.Add(1)
	if m.failure != nil {
		return recovery.Plan{}, m.failure
	}
	var o formStructureObservation
	if err := json.Unmarshal(s.Data, &o); err != nil {
		return recovery.Plan{}, err
	}
	p := formStructurePlan{}
	for _, n := range o.Nodes {
		if !n.Editable || n.Known || n.Document || n.Disabled || n.ReadOnly || !n.Visible {
			continue
		}
		kind := "text"
		switch n.Role {
		case "radiogroup":
			kind = "radio"
		case "group", "checkbox", "switch":
			kind = "checkbox"
		case "combobox":
			kind = "select"
		}
		if n.Tag == "select" {
			kind = "select"
		}
		p.Fields = append(p.Fields, formStructureSelection{Ref: n.Ref, Kind: kind, Options: n.Options})
	}
	if m.omitLast && len(p.Fields) > 0 {
		p.Fields = p.Fields[:len(p.Fields)-1]
	}
	raw, _ := json.Marshal(p)
	return recovery.Plan{SnapshotID: s.ID, Data: raw}, nil
}
func (m *formStructureFixtureModel) Verify(_ context.Context, _ recovery.Request, _ recovery.Snapshot, _ recovery.Plan) error {
	m.verifyCalls.Add(1)
	if m.reject {
		return recovery.Fail(recovery.Rejected, nil)
	}
	return nil
}
func formStructureFixtureRequest() recovery.Request {
	return recovery.Request{Scope: recovery.Scope{Stage: recovery.Form, Platform: "linkedin", Origin: "https://www.linkedin.com", UserID: "fixture"}, Failure: recovery.Failure{Code: recovery.Unrecognized}}
}
func recoverFixtureForm(t *testing.T, page *rod.Page, store recovery.Store, model recovery.Model) (*formStructureAdapter, recovery.Result) {
	t.Helper()
	a := &formStructureAdapter{page: page, known: evalScanFields(t, page)}
	r, err := (recovery.Engine{Store: store, Model: model}).Recover(context.Background(), formStructureFixtureRequest(), a)
	require.NoError(t, err)
	run := &recoveredFormRun{result: r, store: store}
	for i := range a.fields {
		a.fields[i].Recovered.run = run
		run.bindings = append(run.bindings, a.fields[i].Recovered)
	}
	return a, r
}
func richFormMarkup(id, caption string) string {
	return fmt.Sprintf(`<form data-testid="quick-apply-form"><label id="caption-%s">%s</label><div id="%s" role="textbox" contenteditable="true" aria-labelledby="caption-%s" aria-required="true" style="width:300px;min-height:40px;border:1px solid black"></div></form>`, id, caption, id, id)
}

func TestFormStructure_ColdWarmUsesDurableProcedureWithFreshIDs(t *testing.T) {
	page := rodTestPage(t, richFormMarkup("first", "Full name"))
	database := openMappingDB(t)
	ensureRecoveryFixtureUser(t, database, "fixture")
	store := &recovery.DBStore{DB: database}
	model := &formStructureFixtureModel{}
	a, result := recoverFixtureForm(t, page, store, model)
	require.Len(t, a.fields, 1)
	assert.Equal(t, int32(1), model.calls.Load())
	assert.Empty(t, result.MethodID)
	methods, err := store.Lookup(context.Background(), result.Snapshot.Scope, result.Snapshot.Signature)
	require.NoError(t, err)
	assert.Empty(t, methods, "discovery cannot promote")
	snap := captureStepSnapshot(a.fields, nil, "linkedin", 0, "")
	fill := fillRecoveredFormControl(context.Background(), page, snap.Fields[0], "Jane Smith", basicProfile())
	require.NoError(t, fill.Err)
	require.True(t, fill.Filled)
	require.NoError(t, promoteRecoveredFormFields(context.Background(), page, a.fields))
	methods, err = store.Lookup(context.Background(), result.Snapshot.Scope, result.Snapshot.Signature)
	require.NoError(t, err)
	require.Len(t, methods, 1)
	persisted := string(methods[0].Definition)
	assert.NotContains(t, persisted, "Jane Smith")
	assert.NotContains(t, persisted, "Full name")
	assert.NotContains(t, persisted, "first")
	assert.NotContains(t, persisted, "n0")
	require.NoError(t, page.SetDocumentContent(richFormMarkup("replacement", "Preferred name")))
	warm, warmResult := recoverFixtureForm(t, page, store, model)
	require.Len(t, warm.fields, 1)
	assert.Equal(t, 1, warmResult.Metrics.MethodHits)
	assert.Equal(t, int32(1), model.calls.Load())
	assert.Equal(t, int32(1), model.verifyCalls.Load())
	assert.Equal(t, "Preferred name", warm.fields[0].Question)
	snap = captureStepSnapshot(warm.fields, nil, "linkedin", 0, "")
	fill = fillRecoveredFormControl(context.Background(), page, snap.Fields[0], "Jordan", basicProfile())
	require.NoError(t, fill.Err)
	_, err = page.Eval(`()=>{const form=document.querySelector('form');const caption=document.createElement('label');caption.id='additional';caption.textContent='Summary';form.append(caption);const input=document.createElement('div');input.contentEditable='true';input.setAttribute('role','textbox');input.setAttribute('aria-labelledby','additional');input.style.minHeight='30px';form.append(input);}`)
	require.NoError(t, err)
	changed, changedResult := recoverFixtureForm(t, page, store, model)
	require.Len(t, changed.fields, 2)
	assert.Zero(t, changedResult.Metrics.MethodHits)
	assert.Equal(t, int32(2), model.calls.Load())
}
func TestFormStructure_CustomRadioAndControlledCombobox(t *testing.T) {
	cases := []struct{ name, markup, answer, probe string }{
		{"radio", `<h3 id="caption">Shift</h3><div role="radiogroup" aria-labelledby="caption"><button type="button" role="radio" aria-checked="false">Day</button><button type="button" role="radio" aria-checked="false">Night</button></div><script>document.querySelectorAll('[role=radio]').forEach(el=>el.onclick=e=>{window.trusted=e.isTrusted;document.querySelectorAll('[role=radio]').forEach(n=>n.setAttribute('aria-checked',String(n===el)));});</script>`, "Night", `()=>document.querySelector('[role=radio][aria-checked=true]').textContent`},
		{"checkbox with punctuation", `<h3 id="caption">Frameworks</h3><div role="group" aria-labelledby="caption"><button type="button" role="checkbox" aria-checked="false">React, Node</button><button type="button" role="checkbox" aria-checked="false">Other</button></div><script>document.querySelectorAll('[role=checkbox]').forEach(el=>el.onclick=e=>{window.trusted=e.isTrusted;el.setAttribute('aria-checked',String(el.getAttribute('aria-checked')!=='true'));});</script>`, "React, Node", `()=>document.querySelector('[role=checkbox][aria-checked=true]').textContent`},
		{"combobox", `<label id="caption">Preferred office</label><button type="button" role="combobox" aria-labelledby="caption" aria-controls="options" aria-expanded="false">Choose</button><div id="options" role="listbox" hidden><div role="option">Sydney</div><div role="option">Melbourne</div></div><script>const combo=document.querySelector('[role=combobox]'),list=document.querySelector('[role=listbox]');combo.onclick=()=>{list.hidden=false;combo.setAttribute('aria-expanded','true');};list.querySelectorAll('[role=option]').forEach(el=>el.onclick=e=>{window.trusted=e.isTrusted;combo.textContent=el.textContent;combo.setAttribute('aria-expanded','false');list.hidden=true;el.setAttribute('aria-selected','true');});</script>`, "Melbourne", `()=>document.querySelector('[role=combobox]').textContent`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page := rodTestPage(t, `<form data-testid="quick-apply-form">`+tc.markup+`</form>`)
			a, _ := recoverFixtureForm(t, page, &recovery.MemoryStore{}, &formStructureFixtureModel{})
			require.Len(t, a.fields, 1)
			snap := captureStepSnapshot(a.fields, nil, "linkedin", 0, "")
			fill := fillRecoveredFormControl(context.Background(), page, snap.Fields[0], tc.answer, basicProfile())
			require.NoError(t, fill.Err)
			require.True(t, fill.Filled)
			v, err := page.Eval(tc.probe)
			require.NoError(t, err)
			assert.Equal(t, tc.answer, v.Value.String())
			trusted, err := page.Eval(`()=>window.trusted`)
			require.NoError(t, err)
			assert.True(t, trusted.Value.Bool())
		})
	}
}
func TestFormStructure_RejectsIncompleteForeignAndStaleBindings(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form">`+strings.TrimSuffix(strings.TrimPrefix(richFormMarkup("first", "Full name"), `<form data-testid="quick-apply-form">`), `</form>`)+`<label id="second-label">Summary</label><div role="textbox" contenteditable="true" aria-labelledby="second-label" style="min-height:30px">Private draft</div></form>`)
	a := &formStructureAdapter{page: page}
	snapshot, err := a.Capture(context.Background(), formStructureFixtureRequest())
	require.NoError(t, err)
	model := &formStructureFixtureModel{}
	plan, err := model.Propose(context.Background(), formStructureFixtureRequest(), snapshot)
	require.NoError(t, err)
	require.NoError(t, a.Validate(context.Background(), snapshot, plan))
	original, _ := decodeFormStructurePlan(plan)
	short := original
	short.Fields = short.Fields[:1]
	plan.Data, _ = json.Marshal(short)
	assert.Error(t, a.Validate(context.Background(), snapshot, plan))
	foreign := original
	foreign.Fields = append([]formStructureSelection(nil), original.Fields...)
	foreign.Fields[0].Ref = "foreign"
	plan.Data, _ = json.Marshal(foreign)
	assert.Error(t, a.Validate(context.Background(), snapshot, plan))
	plan.Data, _ = json.Marshal(original)
	_, err = page.Eval(`()=>document.querySelector('[contenteditable]').remove()`)
	require.NoError(t, err)
	assert.Equal(t, recovery.Stale, recovery.ErrorCode(a.Validate(context.Background(), snapshot, plan)))
}
func TestFormStructure_CaptureExcludesValuesFilesHandlersAndAuth(t *testing.T) {
	page := rodTestPage(t, `<header><input value="Unrelated secret"></header><form data-testid="quick-apply-form"><label id="caption">Full name</label><div role="textbox" contenteditable="true" aria-labelledby="caption" style="min-height:30px" onclick="window.password='handler-secret'">Private candidate draft</div><input value="private-email@example.com"><span>private-email@example.com</span><input type="file"><span>Jane-Smith-Resume.pdf</span><script>window.token='script-secret';</script></form>`)
	a := &formStructureAdapter{page: page}
	s, err := a.Capture(context.Background(), formStructureFixtureRequest())
	require.NoError(t, err)
	for _, secret := range []string{"Unrelated secret", "Private candidate draft", "private-email@example.com", "Jane-Smith-Resume.pdf", "handler-secret", "script-secret", "onclick"} {
		assert.NotContains(t, string(s.Data), secret)
	}
	require.NoError(t, page.SetDocumentContent(`<form data-testid="quick-apply-form"><input type="password" value="credential-secret"></form>`))
	_, err = a.Capture(context.Background(), formStructureFixtureRequest())
	assert.Equal(t, recovery.AuthRequired, recovery.ErrorCode(err))
}
func TestFormStructure_RejectedSemanticFactsNeverPromote(t *testing.T) {
	page := rodTestPage(t, richFormMarkup("summary", "Describe your relevant experience"))
	store := &recovery.MemoryStore{}
	a, result := recoverFixtureForm(t, page, store, &formStructureFixtureModel{})
	require.NoError(t, promoteRecoveredFormFields(context.Background(), page, a.fields))
	methods, err := store.Lookup(context.Background(), result.Snapshot.Scope, result.Snapshot.Signature)
	require.NoError(t, err)
	assert.Empty(t, methods)
	profile := basicProfile()
	si := StepInterpreter{}
	snap := captureStepSnapshot(a.fields, nil, "linkedin", 0, "")
	interp, err := si.InterpretStep(context.Background(), snap, profile)
	require.NoError(t, err)
	assert.True(t, interp.Paused)
	methods, err = store.Lookup(context.Background(), result.Snapshot.Scope, result.Snapshot.Signature)
	require.NoError(t, err)
	assert.Empty(t, methods)
}

func TestFormStructure_PlanKeyIgnoresEpochRefsAndFieldOrdering(t *testing.T) {
	a := &formStructureAdapter{observation: formStructureObservation{Epoch: "old", Nodes: []formStructureNode{{Ref: "n1", Path: "0.1", Label: "Full name"}, {Ref: "n2", Path: "0.2", Label: "Summary"}}}}
	raw, _ := json.Marshal(formStructurePlan{Fields: []formStructureSelection{{Ref: "n1", Kind: "text"}, {Ref: "n2", Kind: "textarea"}}})
	before, err := a.PlanKey(context.Background(), recovery.Snapshot{}, recovery.Plan{SnapshotID: "old", Data: raw})
	require.NoError(t, err)
	a.observation.Epoch = "new"
	a.observation.Nodes[0].Ref = "fresh1"
	a.observation.Nodes[1].Ref = "fresh2"
	raw, _ = json.Marshal(formStructurePlan{Fields: []formStructureSelection{{Ref: "fresh2", Kind: "textarea"}, {Ref: "fresh1", Kind: "text"}}})
	after, err := a.PlanKey(context.Background(), recovery.Snapshot{}, recovery.Plan{SnapshotID: "new", Data: raw})
	require.NoError(t, err)
	assert.Equal(t, before, after)
	a.observation.Nodes[0].Label = "Another person's name"
	changed, err := a.PlanKey(context.Background(), recovery.Snapshot{}, recovery.Plan{SnapshotID: "new", Data: raw})
	require.NoError(t, err)
	assert.NotEqual(t, before, changed)
}

func TestFormStructure_IndependentRejectionCannotReverifySameMeaning(t *testing.T) {
	page := rodTestPage(t, richFormMarkup("summary", "Summary"))
	store := &recovery.MemoryStore{}
	model := &formStructureFixtureModel{reject: true}
	adapter := &formStructureAdapter{page: page}
	result, err := (recovery.Engine{Store: store, Model: model}).Recover(context.Background(), formStructureFixtureRequest(), adapter)
	require.Error(t, err)
	assert.Equal(t, int32(1), model.verifyCalls.Load())
	assert.Empty(t, result.MethodID)
	methods, lookupErr := store.Lookup(context.Background(), result.Snapshot.Scope, result.Snapshot.Signature)
	require.NoError(t, lookupErr)
	assert.Empty(t, methods)
}
func TestFormStructure_HoverChangedOptionDoesNotClick(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><h3 id="caption">Shift</h3><div role="radiogroup" aria-labelledby="caption"><button type="button" role="radio" aria-checked="false">Day</button><button type="button" role="radio" aria-checked="false">Night</button></div><script>window.clicks=0;document.querySelectorAll('[role=radio]').forEach(el=>{el.onclick=()=>window.clicks++;el.onmousemove=()=>el.textContent='Changed option';});</script></form>`)
	a, _ := recoverFixtureForm(t, page, &recovery.MemoryStore{}, &formStructureFixtureModel{})
	snap := captureStepSnapshot(a.fields, nil, "linkedin", 0, "")
	fill := fillRecoveredFormControl(context.Background(), page, snap.Fields[0], "Night", basicProfile())
	require.Error(t, fill.Err)
	assert.False(t, fill.Filled)
	clicks, err := page.Eval(`()=>window.clicks`)
	require.NoError(t, err)
	assert.Zero(t, clicks.Value.Int())
}

func TestFormStructure_MergedGroupsPreserveNativeAndDocumentControls(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label for="first">First name</label><input id="first"><label for="resume">Resume</label><input id="resume" type="file" accept=".pdf"><h3 id="caption">Frameworks</h3><div role="group" aria-labelledby="caption"><button type="button" role="checkbox" aria-checked="false">React</button><button type="button" role="checkbox" aria-checked="false">Node</button></div></form>`)
	known := evalScanFields(t, page)
	adapter, _ := recoverFixtureForm(t, page, &recovery.MemoryStore{}, &formStructureFixtureModel{})
	require.Len(t, adapter.fields, 1)
	retained, err := adapter.retainUnrecoveredKnown(context.Background(), known)
	require.NoError(t, err)
	require.Len(t, retained, 2)
	types := map[string]bool{}
	for _, field := range retained {
		types[field.Type] = true
	}
	assert.True(t, types["text"])
	assert.True(t, types["file"])
}

func TestFormStructure_ExplicitOwnedComboboxPortal(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label id="caption">Preferred office</label><button type="button" role="combobox" aria-labelledby="caption" aria-controls="owned-list" aria-expanded="false">Choose</button></form><div id="owned-list" role="listbox" hidden><div role="option">Sydney</div><div role="option">Melbourne</div></div><aside><div role="option">Unrelated office</div><input value="unrelated-private-value"></aside><script>const combo=document.querySelector('[role=combobox]'),list=document.getElementById('owned-list');combo.onclick=()=>{list.hidden=false;combo.setAttribute('aria-expanded','true');};list.querySelectorAll('[role=option]').forEach(el=>el.onclick=()=>{combo.textContent=el.textContent;combo.setAttribute('aria-expanded','false');list.hidden=true;el.setAttribute('aria-selected','true');});</script>`)
	adapter, result := recoverFixtureForm(t, page, &recovery.MemoryStore{}, &formStructureFixtureModel{})
	require.Len(t, adapter.fields, 1)
	assert.NotContains(t, string(result.Snapshot.Data), "Unrelated office")
	assert.NotContains(t, string(result.Snapshot.Data), "unrelated-private-value")
	snap := captureStepSnapshot(adapter.fields, nil, "linkedin", 0, "")
	fill := fillRecoveredFormControl(context.Background(), page, snap.Fields[0], "Melbourne", basicProfile())
	require.NoError(t, fill.Err)
	require.True(t, fill.Filled)
}

func TestFormStructure_CustomRolesCannotAuthorizeNativeSubmit(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><h3 id="caption">Shift</h3><div role="radiogroup" aria-labelledby="caption"><button role="radio" aria-checked="false">Day</button><button role="radio" aria-checked="false">Night</button></div></form><script>window.submits=0;document.querySelector('form').onsubmit=e=>{e.preventDefault();window.submits++;};</script>`)
	adapter := &formStructureAdapter{page: page}
	model := &formStructureFixtureModel{}
	_, err := (recovery.Engine{Model: model, Store: &recovery.MemoryStore{}}).Recover(context.Background(), formStructureFixtureRequest(), adapter)
	require.Error(t, err)
	assert.Zero(t, model.verifyCalls.Load())
	submits, err := page.Eval(`()=>window.submits`)
	require.NoError(t, err)
	assert.Zero(t, submits.Value.Int())
}

func TestFormStructure_ProxyUsesOwnedCaptionAndKeepsBrowserIdentity(t *testing.T) {
	page := rodTestPage(t, `<label id="caption">Full name</label><small id="hint">Use your saved personal name</small><form data-testid="quick-apply-form"><div role="textbox" aria-labelledby="caption" aria-describedby="hint"><input id="proxy" placeholder="Legacy fallback" required maxlength="80"></div></form>`)
	known := evalScanFields(t, page)
	require.Len(t, known, 1)
	assert.Equal(t, "Legacy fallback", known[0].Question)
	adapter, _ := recoverFixtureForm(t, page, &recovery.MemoryStore{}, &formStructureFixtureModel{})
	require.Len(t, adapter.fields, 1)
	assert.Equal(t, "proxy", adapter.fields[0].ID)
	assert.Equal(t, "Full name", adapter.fields[0].Question)
	assert.Equal(t, 80, adapter.fields[0].MaxChars)
	retained, err := adapter.retainUnrecoveredKnown(context.Background(), known)
	require.NoError(t, err)
	assert.Empty(t, retained)
	snap := captureStepSnapshot(adapter.fields, nil, "linkedin", 0, "")
	fill := fillRecoveredFormControl(context.Background(), page, snap.Fields[0], "Jane Smith", basicProfile())
	require.NoError(t, fill.Err)
	require.True(t, fill.Filled)
	value, err := page.Eval(`()=>document.getElementById('proxy').value`)
	require.NoError(t, err)
	assert.Equal(t, "Jane Smith", value.Value.String())
}

func TestFormStructure_InvalidProxyValueDoesNotPromote(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label id="caption">Employee number</label><div role="textbox" aria-labelledby="caption"><input id="proxy" placeholder="Legacy fallback" required pattern="[0-9]+"></div></form>`)
	store := &recovery.MemoryStore{}
	adapter, result := recoverFixtureForm(t, page, store, &formStructureFixtureModel{})
	snap := captureStepSnapshot(adapter.fields, nil, "linkedin", 0, "")
	fill := fillRecoveredFormControl(context.Background(), page, snap.Fields[0], "ABC", basicProfile())
	require.Error(t, fill.Err)
	assert.False(t, fill.Filled)
	require.NoError(t, promoteRecoveredFormFields(context.Background(), page, adapter.fields))
	methods, err := store.Lookup(context.Background(), result.Snapshot.Scope, result.Snapshot.Signature)
	require.NoError(t, err)
	assert.Empty(t, methods)
}
