package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/historymatch"
	"github.com/user/jobifai/internal/recovery"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// Re-read before acting and bind one compatible current control. A reused id,
// duplicate label, removed field or conditional rerender cannot redirect a fill.
func fillAdaptiveControl(ctx context.Context, page *rod.Page, field SnapField, value string, profiles ...*domain.ResumeProfile) FieldFillResult {
	var profile *domain.ResumeProfile
	if len(profiles) > 0 {
		profile = profiles[0]
	}
	h := historyFor(field)
	if h != nil {
		if field.BrowserField.Recovered != nil || field.BrowserField.Typeahead {
			return FieldFillResult{Err: errAdaptiveQuestionReview}
		}
		if err := verifyHistory(ctx, page, field, profile, ""); err != nil {
			return FieldFillResult{Err: err}
		}
		if match, ok := historymatch.Match(profile, h.Row); !ok || match.Value != value {
			return FieldFillResult{Err: errAdaptiveQuestionReview}
		}
	}
	if field.BrowserField != nil && field.BrowserField.Recovered != nil {
		return fillRecoveredFormControl(ctx, page, field, value, profile)
	}
	if err := verifyEducationBinding(ctx, page, field, profile); err != nil {
		return FieldFillResult{Err: err}
	}
	currentField, err := currentAdaptiveControl(ctx, page, field)
	if err != nil {
		return FieldFillResult{Err: err}
	}
	if currentField.Typeahead && h != nil {
		return FieldFillResult{Err: errAdaptiveQuestionReview}
	}
	if currentField.Typeahead {
		result := fillAdaptiveTypeahead(ctx, page, currentField, value, adaptiveCityCountry(field, value, profile))
		if result.Filled {
			if err := verifyEducationBinding(ctx, page, field, profile); err != nil {
				return FieldFillResult{Err: err}
			}
		}
		return result
	}
	var selections []string
	if field.Type == SnapTypeCheckbox {
		var ok bool
		selections, ok = checkboxSelections(field, value)
		if !ok {
			return FieldFillResult{Err: fmt.Errorf("adaptive: checkbox answer has no unique current selections")}
		}
		if policyAgreement(field) {
			if currentField.InputType == "select-multiple" || len(selections) != 1 || len(currentField.Options) != 1 {
				return FieldFillResult{Err: fmt.Errorf("adaptive: policy agreement has no unique current choice")}
			}
			return fillAdaptivePolicyCheckbox(ctx, page, currentField, selections[0])
		}
	}
	filled, err := page.Context(ctx).Eval(jsAdaptiveFillControl, currentField, value, selections, h)
	if err != nil {
		return FieldFillResult{Err: err}
	}
	if filled == nil || !filled.Value.Bool() {
		return FieldFillResult{Err: fmt.Errorf("adaptive: field %s did not retain the requested value", field.Ref)}
	}
	if err := verifyHistory(ctx, page, field, profile, value); err != nil {
		return FieldFillResult{Err: err}
	}
	// Date pickers often reformat or clear a typed value once they settle;
	// only a value still shown afterwards counts as filled.
	if field.DateFormat != "" && currentField.Type == "text" {
		retained, err := page.Context(ctx).Eval(jsAdaptiveTextRetained, currentField, value)
		if err != nil {
			return FieldFillResult{Err: err}
		}
		if retained == nil || !retained.Value.Bool() {
			return FieldFillResult{Err: fmt.Errorf("adaptive: date field %s did not keep the requested value", field.Ref)}
		}
	}
	if err := verifyEducationBinding(ctx, page, field, profile); err != nil {
		return FieldFillResult{Err: err}
	}
	return FieldFillResult{Filled: true}
}

// A candidate-confirmed agreement is pressed with browser input. The current
// question and one physical checkbox were already rebound by
// currentAdaptiveControl; do not rely on an untrusted DOM click for consent.
func fillAdaptivePolicyCheckbox(ctx context.Context, page *rod.Page, field formField, label string) FieldFillResult {
	page = page.Context(ctx)
	control, err := page.Sleeper(rod.NotFoundSleeper).ElementByJS(rod.Eval(jsAdaptivePolicyCheckboxTarget, field, label, false))
	if err != nil {
		return FieldFillResult{Err: fmt.Errorf("adaptive: policy checkbox could not be bound: %w", err)}
	}
	checked, err := control.Eval(`()=>this.checked`)
	if err != nil {
		return FieldFillResult{Err: err}
	}
	if !checked.Value.Bool() {
		if _, err := control.Eval(`()=>this.scrollIntoView({block:'center',behavior:'instant'})`); err != nil {
			return FieldFillResult{Err: err}
		}
		point, hitErr := linkedInNativeClickPoint(ctx, control)
		target, useLabel := control, false
		if hitErr != nil {
			labelTarget, labelErr := page.Sleeper(rod.NotFoundSleeper).ElementByJS(rod.Eval(jsAdaptivePolicyCheckboxTarget, field, label, true))
			if labelErr != nil {
				return FieldFillResult{Err: hitErr}
			}
			target, useLabel = labelTarget, true
			point, hitErr = linkedInNativeClickPoint(ctx, labelTarget)
		}
		if hitErr != nil {
			return FieldFillResult{Err: hitErr}
		}
		if err := moveBoundedMouse(ctx, page, *point); err != nil {
			return FieldFillResult{Err: err}
		}
		same, err := target.Eval(`(field,label,useLabel)=>this===(`+jsAdaptivePolicyCheckboxTarget+`)(field,label,useLabel)`, field, label, useLabel)
		if err != nil || same == nil || !same.Value.Bool() {
			return FieldFillResult{Err: fmt.Errorf("adaptive: policy checkbox changed after hover")}
		}
		point, hitErr = probeLinkedInNativeClickPoint(ctx, target)
		if hitErr != nil {
			return FieldFillResult{Err: hitErr}
		}
		fresh, err := page.Eval(jsAdaptivePolicyCheckboxState, field, label)
		if err != nil || fresh == nil || !fresh.Value.Get("found").Bool() || fresh.Value.Get("checked").Bool() {
			return FieldFillResult{Err: fmt.Errorf("adaptive: policy checkbox changed before click")}
		}
		if err := clickBoundedMouse(ctx, page, *point); err != nil {
			return FieldFillResult{Err: err}
		}
	}
	retained, err := page.Eval(jsAdaptivePolicyCheckboxState, field, label)
	if err != nil || retained == nil || !retained.Value.Get("found").Bool() || !retained.Value.Get("checked").Bool() {
		return FieldFillResult{Err: fmt.Errorf("adaptive: policy checkbox did not retain the confirmed choice")}
	}
	return FieldFillResult{Filled: true}
}

const jsAdaptivePolicyCheckboxTarget = `(field,label,useLabel) => {` + jsLinkedInApplyContainerFn + `
 const scope=resolveApplyContainer();if(!scope||!field||!Array.isArray(field.options)||field.options.length!==1)return null;
 const option=field.options[0];if(option.label!==label||!option.id)return null;
 const matches=allInDOM(scope,'input[type="checkbox"]').filter(el=>el.id===option.id&&checkboxOptionCaption(el)===label&&(el.value||el.id)===option.value);
 if(matches.length!==1||matches[0].disabled)return null;
 if(!useLabel)return matches[0];
 const labels=allInDOM(scope,'label[for]').filter(el=>el.htmlFor===option.id);
 return labels.length===1?labels[0]:null;
}`

const jsAdaptivePolicyCheckboxState = `(field,label) => {` + jsLinkedInApplyContainerFn + `
 const scope=resolveApplyContainer();if(!scope||!field||!Array.isArray(field.options)||field.options.length!==1)return {found:false};
 const option=field.options[0];if(option.label!==label||!option.id)return {found:false};
 const matches=allInDOM(scope,'input[type="checkbox"]').filter(el=>el.id===option.id&&checkboxOptionCaption(el)===label&&(el.value||el.id)===option.value);
 return matches.length===1?{found:true,checked:matches[0].checked}:{found:false};
}`

// currentAdaptiveControl re-reads the form and binds the one current control
// compatible with field.
func currentAdaptiveControl(ctx context.Context, page *rod.Page, field SnapField) (formField, error) {
	raw, err := page.Context(ctx).Eval(jsScanFields, map[string]any{"includeAnsweredRadios": true, "includeAnsweredFields": true})
	if err != nil || raw == nil {
		return formField{}, fmt.Errorf("adaptive: current controls unreadable")
	}
	var current []formField
	if err := json.Unmarshal([]byte(raw.Value.String()), &current); err != nil {
		return formField{}, err
	}
	snap := captureStepSnapshot(current, nil, "", 0, "")
	// Vacancy scope is checked by the adapter before every side effect. It is
	// separate from the current control's observable identity.
	control := field
	control.JobContext = ""
	control.ProfileRecordPath = ""
	var matches []formField
	for i, f := range snap.Fields {
		if f.FieldSignature("") != control.FieldSignature("") {
			continue
		}
		if field.ControlID != "" && f.ControlID != field.ControlID {
			continue
		}
		matches = append(matches, current[i])
	}
	if len(matches) != 1 {
		return formField{}, recovery.Fail(recovery.Stale, fmt.Errorf("current control for %s is absent or ambiguous", field.Ref))
	}
	if field.BrowserField != nil && field.BrowserField.ApplicationHeading != matches[0].ApplicationHeading {
		return formField{}, errAdaptiveQuestionReview
	}
	return matches[0], nil
}

// verifyAdaptiveControlValue confirms that a filled text box or dropdown still
// shows value. Recovered controls are re-read with the same read-only check
// their own fill ends with.
func verifyAdaptiveControlValue(ctx context.Context, page *rod.Page, field SnapField, value string) error {
	if field.BrowserField != nil && field.BrowserField.Recovered != nil {
		return verifyRecoveredFormAccepted(ctx, page, field.BrowserField.Recovered, value)
	}
	currentField, err := currentAdaptiveControl(ctx, page, field)
	if err != nil {
		return err
	}
	shown, err := page.Context(ctx).Eval(jsAdaptiveValueShown, currentField, value)
	if err != nil {
		return err
	}
	if shown == nil || !shown.Value.Bool() {
		return fmt.Errorf("adaptive: field %s no longer shows the requested value", field.Ref)
	}
	return nil
}

// Only an affirmative candidate-city field, filled with the current saved city,
// may use a country qualifier. Vacancy location and model text cannot supply it.
func adaptiveCityCountry(field SnapField, value string, profile *domain.ResumeProfile) string {
	if profile == nil || strings.TrimSpace(profile.PersonalInformation.City) == "" ||
		!strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(profile.PersonalInformation.City)) {
		return ""
	}
	switch countryWords(field.Label) {
	case "city", "town", "city town", "location city":
	default:
		return ""
	}
	contextText := strings.ToLower(field.Label + " " + field.Group + " " + field.HelpText)
	if personalBindingContextIsQualified(contextText) || isJobDependentQuestion(contextText) || manualDeclaration(field) {
		return ""
	}
	regionCode := profilePhoneRegion(profile.PersonalInformation.Country, nil)
	region, err := language.ParseRegion(regionCode)
	if regionCode == "" || err != nil || !region.IsCountry() {
		return ""
	}
	return display.English.Regions().Name(region)
}

// Autocomplete accepts one associated exact suggestion, or a uniquely qualified
// saved city/country tuple. Trusted input alone never proves a selection.
func fillAdaptiveTypeahead(ctx context.Context, page *rod.Page, field formField, value, country string) FieldFillResult {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	page = page.Context(ctx)
	el, err := page.ElementByJS(rod.Eval(jsAdaptiveTypeaheadInput, field))
	if err != nil {
		return FieldFillResult{Err: err}
	}
	// Rod's focus/input helpers wait for animation frames before focusing.
	// Hydrated application frames may freeze RAF; focus/select synchronously
	// and dispatch the actual replacement as bounded trusted browser input.
	if _, err = el.Eval(`()=>{this.scrollIntoView({block:'nearest',behavior:'instant'});this.focus();this.select();}`); err != nil {
		return FieldFillResult{Err: err}
	}
	if err = (proto.InputInsertText{Text: ""}).Call(page); err != nil {
		return FieldFillResult{Err: err}
	}
	for _, char := range value {
		ch := string(char)
		for _, event := range []proto.InputDispatchKeyEvent{
			{Type: proto.InputDispatchKeyEventTypeKeyDown, Key: ch},
			{Type: proto.InputDispatchKeyEventTypeChar, Key: ch, Text: ch, UnmodifiedText: ch},
			{Type: proto.InputDispatchKeyEventTypeKeyUp, Key: ch},
		} {
			if err = event.Call(page); err != nil {
				return FieldFillResult{Err: err}
			}
		}
	}
	for {
		probe, probeErr := page.Eval(jsAdaptiveTypeaheadSuggestion, field, value, false, country)
		if probeErr != nil {
			return FieldFillResult{Err: probeErr}
		}
		if probe.Value.String() == "ambiguous" {
			return FieldFillResult{Err: fmt.Errorf("%w: autocomplete suggestions are ambiguous", errAdaptiveQuestionReview)}
		}
		if probe.Value.String() == "ready" {
			break
		}
		select {
		case <-ctx.Done():
			return FieldFillResult{Err: fmt.Errorf("%w: no verified autocomplete suggestion", errAdaptiveQuestionReview)}
		case <-time.After(100 * time.Millisecond):
		}
	}
	option, err := page.ElementByJS(rod.Eval(jsAdaptiveTypeaheadSuggestion, field, value, true, country))
	if err != nil {
		return FieldFillResult{Err: err}
	}
	selected, err := option.Eval(`()=>this.textContent`)
	if err != nil {
		return FieldFillResult{Err: err}
	}
	if _, err = option.Eval(`()=>this.scrollIntoView({block:'nearest',behavior:'instant'})`); err != nil {
		return FieldFillResult{Err: err}
	}
	shape, err := option.Shape()
	if err != nil || shape.OnePointInside() == nil {
		return FieldFillResult{Err: fmt.Errorf("%w: autocomplete suggestion has no clickable point", errAdaptiveQuestionReview)}
	}
	if err = moveBoundedMouse(ctx, page, *shape.OnePointInside()); err != nil {
		return FieldFillResult{Err: err}
	}
	fresh, err := option.Eval(`(field,value,country,selected)=>this===(`+jsAdaptiveTypeaheadSuggestion+`)(field,value,true,country)&&this.textContent===selected`, field, value, country, selected.Value.String())
	if err != nil || fresh == nil || !fresh.Value.Bool() {
		return FieldFillResult{Err: fmt.Errorf("%w: autocomplete suggestion changed before selection", errAdaptiveQuestionReview)}
	}
	point, err := adaptiveTypeaheadClickPoint(ctx, page, option)
	if err != nil {
		return FieldFillResult{Err: err}
	}
	fresh, err = option.Eval(`(field,value,country,selected)=>this===(`+jsAdaptiveTypeaheadSuggestion+`)(field,value,true,country)&&this.textContent===selected`, field, value, country, selected.Value.String())
	if err != nil || fresh == nil || !fresh.Value.Bool() {
		return FieldFillResult{Err: fmt.Errorf("%w: autocomplete suggestion changed before click", errAdaptiveQuestionReview)}
	}
	if err = clickBoundedMouse(ctx, page, *point); err != nil {
		return FieldFillResult{Err: err}
	}
	accepted, err := page.Eval(jsAdaptiveTypeaheadAccepted, field, value, country, selected.Value.String())
	if err != nil {
		return FieldFillResult{Err: err}
	}
	if !accepted.Value.Bool() {
		return FieldFillResult{Err: fmt.Errorf("%w: autocomplete selection was not accepted", errAdaptiveQuestionReview)}
	}
	return FieldFillResult{Filled: true}
}

func adaptiveTypeaheadClickPoint(ctx context.Context, page *rod.Page, option *rod.Element) (*proto.Point, error) {
	if page.IsIframe() {
		// CDP's quads and node-at-point check include frame offsets. A local
		// document.elementFromPoint coordinate cannot be dispatched to the root.
		return option.Context(ctx).Interactable()
	}
	return linkedInNativeClickPoint(ctx, option)
}

const jsAdaptiveTypeaheadHelpers = jsLinkedInApplyContainerFn + `
 const inputFor=field=>{
  const scope=resolveApplyContainer();if(!scope)return null;
  const inputs=allInDOM(scope,'input,textarea').filter(el=>!['hidden','file','radio','checkbox','submit','button','reset','image'].includes((el.type||'text').toLowerCase()));
  const candidates=field.id?inputs.filter(el=>el.id===field.id):inputs.filter((_,i)=>i===field.index);
  return candidates.length===1&&visible(candidates[0])&&!candidates[0].disabled&&!candidates[0].readOnly?candidates[0]:null;
 };
 const visible=el=>{if(!el)return false;for(let p=el;p;p=p.parentElement){const s=getComputedStyle(p);if(p.hidden||p.inert||p.getAttribute('aria-hidden')==='true'||s.display==='none'||s.visibility==='hidden')return false;}const r=el.getBoundingClientRect();return r.width>0&&r.height>0;};
 const listsFor=el=>{
  const ids=[...(el.getAttribute('aria-controls')||'').split(/\s+/),...(el.getAttribute('aria-owns')||'').split(/\s+/)].filter(Boolean);
  if(ids.length){
   const unique=[...new Set(ids)],lists=unique.map(id=>allInDOM(document,'[id]').filter(node=>node.id===id));
   const owners=allInDOM(document,'input,textarea').filter(input=>unique.some(id=>[...(input.getAttribute('aria-controls')||'').split(/\s+/),...(input.getAttribute('aria-owns')||'').split(/\s+/)].includes(id)));
   return owners.length===1&&owners[0]===el&&lists.every(nodes=>nodes.length===1)?lists.map(nodes=>nodes[0]).filter(visible):[];
  }
  const host=el.closest('.search-basic-typeahead,[data-test-single-typeahead-entity-form-component]');
  return host&&host.querySelectorAll('input[role=combobox]').length===1?[host]:[];
 };
 const normalize=s=>String(s||'').replace(/\s+/g,' ').trim().toLowerCase();
 const suggestionMatches=(text,value,country)=>{
  if(normalize(text)===normalize(value))return true;
  if(!country)return false;
  const parts=String(text||'').split(',').map(normalize);
  return parts.length>=2&&parts.every(Boolean)&&parts[0]===normalize(value)&&parts[parts.length-1]===normalize(country);
 };
`
const jsAdaptiveTypeaheadInput = `(field)=>{` + jsAdaptiveTypeaheadHelpers + `return inputFor(field);}`
const jsAdaptiveTypeaheadSuggestion = `(field,value,element,country)=>{` + jsAdaptiveTypeaheadHelpers + `
 const input=inputFor(field);if(!input)return element?null:'missing';
 const options=[...new Set(listsFor(input).flatMap(list=>[...list.querySelectorAll('[role=option],.basic-typeahead__selectable,.search-typeahead-v2__hit')]))].filter(visible).filter(el=>el.getAttribute('aria-disabled')!=='true'&&suggestionMatches(el.textContent,value,country));
 // A saved city/country may have duplicate native rows for the same complete
 // city/state/country caption. They express one answer. Different captions,
 // generic autocomplete duplicates and unqualified cities remain ambiguous.
 const equivalent=country&&options.length>1&&options.every(el=>normalize(el.textContent)===normalize(options[0].textContent)&&String(el.textContent).split(',').length>=3);
 const unique=options.length===1||equivalent;
 if(element)return unique?options[0]:null;
 return options.length>1&&!equivalent?'ambiguous':unique?'ready':'missing';
}`
const jsAdaptiveTypeaheadAccepted = `(field,value,country,selected)=>{` + jsAdaptiveTypeaheadHelpers + `
 const el=inputFor(field);return !!el&&suggestionMatches(el.value,value,country)&&normalize(el.value)===normalize(selected||value)&&el.getAttribute('aria-invalid')!=='true'&&el.checkValidity()&&(el.getAttribute('aria-expanded')==='false'||!listsFor(el).some(list=>[...list.querySelectorAll('[role=option],.basic-typeahead__selectable,.search-typeahead-v2__hit')].some(visible)));
}`

// jsAdaptiveTextRetained re-reads a filled text control after the page has
// had time to react, using the same identity rules as jsAdaptiveFillControl.
const jsAdaptiveTextRetained = `(field, value) => {` + jsLinkedInApplyContainerFn + `
 return new Promise(resolve => setTimeout(() => {
  const scope=resolveApplyContainer();
  if(!scope)return resolve(false);
  let candidates=field.id?allInDOM(scope,'input,textarea').filter(el=>el.id===field.id):[];
  if(!field.id){
   const inputs=allInDOM(scope,'input,textarea').filter(el=>{
    const type=(el.type||'text').toLowerCase();
    if(['hidden','file','radio','checkbox','submit','button','reset','image'].includes(type))return false;
    const r=el.getBoundingClientRect();return r.width>0&&r.height>0;
   });
   if(inputs[field.index])candidates=[inputs[field.index]];
  }
  if(candidates.length!==1)return resolve(false);
  const el=candidates[0];
  resolve(el.value===String(value)&&el.checkValidity());
 }, 250));
}`

const jsAdaptiveValueShown = `(field, value) => {` + jsLinkedInApplyContainerFn + `
 const scope=resolveApplyContainer();
 if(!scope)return false;
 const normalized=s=>String(s||'').trim().toLowerCase();
 let candidates=field.id?allInDOM(scope,'input,select,textarea').filter(el=>el.id===field.id):[];
 if(!field.id&&field.type==='text'){
  const inputs=allInDOM(scope,'input,textarea').filter(el=>{
   const type=(el.type||'text').toLowerCase();
   if(['hidden','file','radio','checkbox','submit','button','reset','image'].includes(type))return false;
   const r=el.getBoundingClientRect();return r.width>0&&r.height>0;
  });
  if(inputs[field.index])candidates=[inputs[field.index]];
 }
 if(candidates.length!==1)return false;
 const el=candidates[0];
 if(el.tagName==='SELECT'){
  const options=[...el.options].filter(opt=>!opt.disabled&&(normalized(opt.text)===normalized(value)||normalized(opt.value)===normalized(value)));
  return options.length===1&&options[0].selected&&el.checkValidity();
 }
 return el.value===String(value)&&el.checkValidity();
}`

const jsAdaptiveFillControl = `(field, value, checkboxSelection,history) => {` + jsLinkedInApplyContainerFn + jsHistoryRows + `
 const scope=resolveApplyContainer();
 if(!scope)return false;
 const normalized=s=>String(s||'').trim().toLowerCase();
 const byID=(selector,id)=>allInDOM(scope,selector).filter(el=>el.id===id);
 const fire=el=>{el.dispatchEvent(new Event('input',{bubbles:true}));el.dispatchEvent(new Event('change',{bubbles:true}));el.dispatchEvent(new Event('blur',{bubbles:true}));};
 if(field.inputType==='select-multiple'){
  const expected=field.options||[], selected=new Set(checkboxSelection);
  if(!field.id||!selected.size||selected.size!==checkboxSelection.length)return false;
  const read=()=>{
   if(resolveApplyContainer()!==scope)return null;
   const controls=byID('select',field.id);
   if(controls.length!==1||!controls[0].multiple||controls[0].matches(':disabled'))return null;
   const el=controls[0], all=[...el.options];
   if(all.some(o=>o.selected&&o.matches(':disabled')))return null;
   const options=all.filter(o=>!o.matches(':disabled')&&o.value!=='');
   if(options.length!==expected.length||new Set(options.map(o=>o.value)).size!==options.length||new Set(options.map(o=>normalized(o.text))).size!==options.length)return null;
   if(options.some((o,i)=>o.text.trim()!==expected[i].label||o.value!==expected[i].value))return null;
   if([...selected].some(label=>!options.some(o=>o.text.trim()===label)))return null;
   return el;
  };
  const el=read();if(!el)return false;
  for(const opt of el.options)opt.selected=opt.value!==''&&selected.has(opt.text.trim());
  fire(el);
  const fresh=read();
  return !!fresh&&fresh===el&&fresh.checkValidity()&&fresh.selectedOptions.length===selected.size&&[...fresh.selectedOptions].every(o=>selected.has(o.text.trim()));
 }
 if(field.type==='checkbox'){
  const options=field.options||[];
  const single=options.filter(opt=>normalized(opt.label)===normalized(value)||normalized(opt.value)===normalized(value));
  const labels=Array.isArray(checkboxSelection)?checkboxSelection:(single.length===1?[single[0].label]:[]);
  if(!labels.length||new Set(labels.map(normalized)).size!==labels.length)return false;
  const selected=new Set();
  for(const label of labels){const matches=options.map((opt,index)=>normalized(opt.label)===normalized(label)?index:-1).filter(index=>index>=0);if(matches.length!==1)return false;selected.add(matches[0]);}
  const resolveGroup=()=>{
   if(resolveApplyContainer()!==scope)return null;
   const group=options.map(opt=>{
    const controls=opt.id?byID('input[type=checkbox]',opt.id):allInDOM(scope,'input[type=checkbox]').filter(el=>el.name===field.name&&el.value===opt.value);
    if(controls.length!==1)return null;
    const control=controls[0];
    if((control.value||control.id)!==opt.value||(control.name&&control.name!==field.name))return null;
    const associated=control.id?allInDOM(scope,'label[for]').filter(el=>el.htmlFor===control.id):[];
    if(associated.length>1)return null;
    if(normalized(checkboxOptionCaption(control))!==normalized(opt.label))return null;
    return control;
   });
   if(group.some((control,index)=>!control||(control.disabled&&(selected.has(index)||control.checked))))return null;
   return group;
  };
  // A read-only pass cannot rerender the page. Rebind the whole group
  // after every mutation, including the last, before trusting its state.
  let group=resolveGroup();if(!group)return false;
  for(let index=0;index<options.length;index++){
   const control=group[index];
   if(control.checked!==selected.has(index)){
    control.click();fire(control);
    group=resolveGroup();if(!group)return false;
   }
  }
  return !!group&&group.every((control,index)=>control.checked===selected.has(index)&&control.checkValidity());
 }
 if(field.type==='radio'){
  const options=(field.options||[]).filter(opt=>normalized(opt.label)===normalized(value)||normalized(opt.value)===normalized(value));
  if(options.length!==1)return false;
  const option=options[0];
  const choices=option.id?byID('input[type="'+field.type+'"]',option.id):allInDOM(scope,'input[type="'+field.type+'"]').filter(el=>el.name===field.name&&el.value===option.value);
  if(choices.length!==1||choices[0].disabled)return false;
  const choice=choices[0];
  if(!choice.checked)choice.click();
  fire(choice);
  return choice.checked&&choice.checkValidity();
 }
 let candidates=field.id?byID('input,select,textarea',field.id):[];
 if(!field.id&&field.type==='text'){
  const inputs=allInDOM(scope,'input,textarea').filter(el=>{
   const type=(el.type||'text').toLowerCase();
   if(['hidden','file','radio','checkbox','submit','button','reset','image'].includes(type))return false;
   const r=el.getBoundingClientRect();return r.width>0&&r.height>0;
  });
  if(inputs[field.index])candidates=[inputs[field.index]];
 }
 if(candidates.length!==1)return false;
 const el=candidates[0];
 if(el.disabled||el.readOnly)return false;
 if(history){
  const rows=historyRows(scope);
  const targets=rows.filter(t=>t.id===field.id);
  const sameRow=t=>t.row&&Object.entries(history.row).every(([key,v])=>(t.row[key]||'')===v);
  if(rows.filter(sameRow).length!==1)return false;
  if(el.value||targets.length!==1||targets[0].blocked||targets[0].observed||!sameRow(targets[0]))return false;
 }
 const view=el.ownerDocument.defaultView;
 let next=String(value);
 let proto=el.tagName==='SELECT'?view.HTMLSelectElement.prototype:el.tagName==='TEXTAREA'?view.HTMLTextAreaElement.prototype:view.HTMLInputElement.prototype;
 if(el.tagName==='SELECT'){
  const options=[...el.options].filter(opt=>!opt.disabled&&(normalized(opt.text)===normalized(value)||normalized(opt.value)===normalized(value)));
  if(options.length!==1)return false;
  next=options[0].value;
 }
 const setter=Object.getOwnPropertyDescriptor(proto,'value').set;
 setter.call(el,next);fire(el);
 return el.value===next && el.checkValidity();
}`

type permissionControlChecker interface {
	checkPermissionControl(context.Context, SnapField) error
}

func (f *linkedInRodFiller) checkPermissionControl(ctx context.Context, field SnapField) error {
	return checkPermissionControl(ctx, f.page, field)
}
func (f *seekRodFiller) checkPermissionControl(ctx context.Context, field SnapField) error {
	return checkPermissionControl(ctx, f.page, field)
}
func (f *greenhouseRodFiller) checkPermissionControl(ctx context.Context, field SnapField) error {
	return checkPermissionControl(ctx, f.page, field)
}
func checkPermissionControl(ctx context.Context, page *rod.Page, field SnapField) error {
	current, err := currentAdaptiveControl(ctx, page, field)
	if err != nil {
		return err
	}
	if current.ValidationErr != "" || current.HelpText != field.HelpText {
		return errAdaptiveQuestionReview
	}
	return nil
}
