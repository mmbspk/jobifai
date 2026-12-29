package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/historymatch"
)

// History reconciliation is opt-in and runs inside the existing browser meter.
// Restrict to declared groups inside the currently owned application container.
// No free text from the page is sent to a model or saved in a mapping.
const jsHistoryRows = `
function historyRows(scope) {
 const clean=s=>String(s||'').replace(/\s+/g,' ').trim();
 const label=el=>clean(el.labels?.[0]?.textContent||el.getAttribute('aria-label')).replace(/[ *:]+$/,'').toLowerCase();
 const read=el=>!el.value?'':clean(el.tagName==='SELECT'?el.selectedOptions[0]?.textContent:el.value);
 const names=new Map(Object.entries({
  'employer':'Employer','company':'Employer','company name':'Employer','employer name':'Employer',
  'job title':'Title','position':'Title','position title':'Title',
  'institution':'School','institution name':'School','school':'School','school name':'School','university':'School','college':'School',
  'degree':'Degree','qualification':'Degree','education degree':'Degree','field of study':'Subject','major':'Subject',
  'start year':'Start','end year':'End','graduation year':'End','year of completion':'End',
  'location':'Location','work location':'Location','job location':'Location','school location':'Location','institution location':'Location','employer location':'Location'
 }));
 const rows=[];
 const groups=allInDOM(scope,'fieldset,[role="group"]');
 if(groups.length>100)throw Error('too many history groups');
 for(const group of groups){
  const controls=allInDOM(group,'input,select,textarea').filter(el=>visibleDocumentUploadElement(el)&&el.closest('fieldset,[role="group"]')===group);
  const named=controls.map(el=>[names.get(label(el)),el]).filter(([key])=>key);
  if(!named.some(([key])=>key==='School'||key==='Employer'))continue;
  const values={},keys=new Set();
  // A framework may keep the old controls visible during asynchronous
  // replacement. Defer through the existing review path until the row settles.
  let ambiguous=!!group.closest('[aria-busy="true" i],[inert]');
  for(const [key,el] of named){
   // Empty required fields can be filled. A custom rejection or an invalid
   // existing value must survive a rescan even without aria-invalid.
   if(el.closest('[aria-busy="true" i],[inert]')||el.validity?.customError||(read(el)&&el.validity?.valid===false))ambiguous=true;
   if(keys.has(key)||el.multiple||read(el).length>250||el.type==='password'||el.type==='hidden'||el.getAttribute('aria-invalid')==='true')ambiguous=true;
   if(el.getAttribute('aria-label')&&names.get(clean(el.getAttribute('aria-label')).toLowerCase().replace(/[ *:]+$/,''))!==key)ambiguous=true;
   keys.add(key);values[key]=read(el);
  }
  if(keys.has('School')&&keys.has('Employer'))ambiguous=true;
  for(const [key,el] of named){
   if(!['Location','Degree','Subject'].includes(key)){
    if(read(el)&&el.id)rows.push({id:el.id,anchor:true,observed:read(el),blocked:ambiguous||el.getAttribute('aria-invalid')==='true'});
    continue;
   }
   if(key!=='Location'&&!keys.has('School'))continue;
   const row={...values,Field:key.toLowerCase()};
   delete row[key];delete row.Location;
   rows.push({id:el.id,row,observed:read(el),blocked:ambiguous||!el.id||el.matches(':disabled')||el.readOnly||el.getAttribute('aria-disabled')==='true'||el.getAttribute('aria-invalid')==='true'||el.getAttribute('role')==='combobox'||el.hasAttribute('list')});
  }
 }
 return rows;
}
`

const scanHistory = `async()=>{` + jsLinkedInApplyContainerFn + jsHistoryRows + `
 const read=()=>{const scope=resolveApplyContainer();return scope?historyRows(scope):[]};
 const initial=JSON.stringify(read());
 if(initial==='[]')return initial;
 await new Promise(done=>setTimeout(done,180));
 const settled=JSON.stringify(read());
 return initial===settled?settled:'null';
}`

type historyBinding struct {
	Anchor   bool             `json:"anchor"`
	ID       string           `json:"id"`
	Row      historymatch.Row `json:"row"`
	Observed string           `json:"observed"`
	Blocked  bool             `json:"blocked"`
	owner    string
	platform domain.Platform
}

func historyEnabled() bool { return os.Getenv("JOBIFAI_HISTORY_RECONCILIATION") == "enabled" }

func (b *Bot) bindHistory(ctx context.Context, page *rod.Page, fields []formField, profile *domain.ResumeProfile) error {
	if !historyEnabled() || b.cfg.UserID == "" || (b.cfg.Platform != domain.PlatformLinkedIn && b.cfg.Platform != domain.PlatformSeek) {
		return nil
	}
	raw, err := page.Context(ctx).Timeout(3 * time.Second).Eval(scanHistory)
	if err != nil {
		return fmt.Errorf("%w: history controls unavailable", errAdaptiveQuestionReview)
	}
	var rows []historyBinding
	if json.Unmarshal([]byte(raw.Value.String()), &rows) != nil || rows == nil {
		return fmt.Errorf("%w: history controls changed while reading", errAdaptiveQuestionReview)
	}
	seen := map[string]bool{}
	assigned := map[string]*historyBinding{}
	for _, row := range rows {
		if row.ID == "" || seen[row.ID] {
			return fmt.Errorf("%w: history control identity unavailable", errAdaptiveQuestionReview)
		}
		seen[row.ID] = true
		row.owner, row.platform = b.cfg.UserID, b.cfg.Platform
		for i := range fields {
			f := &fields[i]
			if f.ID != row.ID {
				continue
			}
			f.history = &row
			if matched, ok := historymatch.Match(profile, row.Row); ok {
				f.ProfileRecordPath = matched.Path
				k := matched.Path + "/" + row.Row.Field
				if prior := assigned[k]; prior != nil {
					prior.Blocked = true
					row.Blocked = true
				}
				assigned[k] = &row
			}
		}
	}
	return nil
}

func historyFor(f SnapField) *historyBinding {
	if f.BrowserField == nil {
		return nil
	}
	return f.BrowserField.history
}

func (si *StepInterpreter) historyResolution(ctx context.Context, snap StepSnapshot, f SnapField, profile *domain.ResumeProfile) FieldResolution {
	h := historyFor(f)
	hold := func(reason PendingReason) FieldResolution {
		return FieldResolution{Ref: f.Ref, Source: SourceReview, Action: ActionSkip, Pending: true, Reason: reason}
	}
	if !historyEnabled() || h.owner == "" || h.owner != si.KnowledgeUser || string(h.platform) != snap.Platform || f.ControlID != h.ID || h.Blocked || f.ValidationErr != "" || f.BrowserField.Recovered != nil || f.BrowserField.Typeahead || f.Truncated || manualDeclaration(f) || f.Type != SnapTypeText && f.Type != SnapTypeSelect {
		return hold(PendingAmbiguous)
	}
	if h.Anchor {
		if h.Observed == "" {
			return hold(PendingAmbiguous)
		}
		return FieldResolution{Ref: f.Ref, Source: SourceProfile, Action: ActionSkip}
	}
	m, ok := historymatch.Match(profile, h.Row)
	if !ok || m.Path != f.ProfileRecordPath {
		return hold(PendingAmbiguous)
	}
	if h.Observed != "" {
		if !strings.EqualFold(h.Observed, m.Value) {
			return hold(PendingAmbiguous)
		}
		return FieldResolution{Ref: f.Ref, Source: SourceProfile, Action: ActionSkip}
	}
	if !f.Required && !si.AnswerOptional {
		return FieldResolution{Ref: f.Ref, Action: ActionSkip, Source: SourceReview, Reason: PendingOptional}
	}
	if checker, ok := si.Knowledge.(conflictChecker); ok && checker.conflicts(ctx, si.KnowledgeUser, snap, f) {
		return hold(PendingAmbiguous)
	}
	if !bindingValueCompatible(f, "", m.Value) {
		return hold(PendingInvalidOption)
	}
	if f.Type == SnapTypeSelect {
		matches := 0
		for _, o := range f.Options {
			if strings.EqualFold(strings.TrimSpace(o), m.Value) {
				matches++
			}
		}
		if matches != 1 {
			return hold(PendingInvalidOption)
		}
	}
	return makeText(f.Ref, m.Value)
}

// Rebind immediately before writing and after framework change handlers settle.
// Keep the normal control identity, choice and value checks in the executor.
func verifyHistory(ctx context.Context, page *rod.Page, f SnapField, p *domain.ResumeProfile, expected string) error {
	h := historyFor(f)
	if h == nil {
		return nil
	}
	m, ok := historymatch.Match(p, h.Row)
	if !historyEnabled() || !ok || h.Blocked || m.Path != f.ProfileRecordPath || h.Observed != "" || expected != "" && m.Value != expected {
		return errAdaptiveQuestionReview
	}
	raw, err := page.Context(ctx).Timeout(3 * time.Second).Eval(scanHistory)
	if err != nil {
		return errAdaptiveQuestionReview
	}
	var rows []historyBinding
	if json.Unmarshal([]byte(raw.Value.String()), &rows) != nil {
		return errAdaptiveQuestionReview
	}
	hits := 0
	for _, row := range rows {
		if row.ID != f.ControlID {
			// A delayed autofill may insert another row for the same profile
			// field with a fresh DOM ID after the original snapshot.
			if row.Row.Field == h.Row.Field {
				if other, matched := historymatch.Match(p, row.Row); matched && other.Path == m.Path {
					return errAdaptiveQuestionReview
				}
			}
			continue
		}
		if row.Blocked || row.Row != h.Row || !strings.EqualFold(row.Observed, expected) {
			return errAdaptiveQuestionReview
		}
		hits++
	}
	if hits != 1 {
		return errAdaptiveQuestionReview
	}
	return nil
}
