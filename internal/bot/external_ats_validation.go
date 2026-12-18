package bot

// external_ats_validation.go reads employer validation on a Greenhouse form
// after a step failed (story #222), so a shared question meaning whose fact
// answer the employer visibly rejected can be reported like on the Adaptive
// and Legacy paths.
//
// The read is one bounded, read-only scan of the current page: no input, no
// click, no navigation, no retry. A control counts only when all of these
// hold on the fresh read:
//   - the page is still the anchored Greenhouse application (tenant and job);
//   - exactly one application form is visible and holds the control;
//   - the control is the same one that was filled: same unique DOM id and the
//     same question meaning on a fresh scan;
//   - it is a native text input, textarea or single select, still holding
//     exactly the value the fact answer planned;
//   - it is marked aria-invalid="true" and names, through aria-describedby or
//     aria-errormessage, a unique visible element inside the form that is
//     marked as an error (role="alert" or an "error" class) and has text;
//   - that text is not a "required" or "blank" message, which on a field that
//     holds a value means the page did not register the fill.
//
// Anything else (radio and checkbox groups, custom comboboxes, rich text,
// split dates, errors shown only by position or a form-level summary) is
// refused, because the message cannot be tied to one filled answer reliably.

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

// errGreenhouseStepUnchanged: Next was clicked and the same step is still
// showing, the only navigation failure after which a rescan is meaningful.
var errGreenhouseStepUnchanged = errors.New("external_ats: step did not advance after click")

const greenhouseValidationReadTimeout = 3 * time.Second

// Messages that say a value is missing describe the page's state, not the answer.
var reGreenhouseMissingValue = regexp.MustCompile(`(?i)\b(required|blank|empty|missing|fill (in|out) this field|complete this field)\b`)

// jsGreenhouseValidationRead returns, for each requested control id, whether
// the control is a current invalid native control in the application form,
// its current value, and the error messages it explicitly references.
const jsGreenhouseValidationRead = `(ids) => {` + jsGreenhouseFormScopeFn + `
 const form = resolveGreenhouseApplicationForm();
 if (!form) return null;
 const unique = id => {
  const found = [...document.querySelectorAll('[id]')].filter(node => node.id === id);
  return found.length === 1 ? found[0] : null;
 };
 const errorMarked = node => node.getAttribute('role') === 'alert'
  || [...node.classList].some(c => /(^|[-_])(error|invalid)([-_]|$)/i.test(c));
 return ids.map(id => {
  const el = unique(id);
  if (!el || !form.contains(el) || !el.matches('input,textarea,select') || !greenhouseElementVisible(el)
      || el.disabled || el.getAttribute('aria-invalid') !== 'true') return {id, ok: false};
  let value = '';
  if (el.tagName === 'SELECT') {
   if (el.multiple || el.selectedOptions.length !== 1) return {id, ok: false};
   value = el.selectedOptions[0].textContent || '';
  } else if (el.tagName === 'INPUT' && /^(checkbox|radio|file|hidden|password|submit|button|reset|image)$/i.test(el.type)) {
   return {id, ok: false};
  } else {
   value = el.value;
  }
  const refs = [...new Set(((el.getAttribute('aria-describedby') || '') + ' ' + (el.getAttribute('aria-errormessage') || '')).split(/\s+/).filter(Boolean))];
  const messages = [];
  for (const ref of refs) {
   const node = unique(ref);
   if (!node || node === el || !form.contains(node) || node.contains(el) || node.querySelector('input,textarea,select')
       || !greenhouseElementVisible(node) || !errorMarked(node)) continue;
   const text = (node.textContent || '').replace(/\s+/g, ' ').trim();
   if (text) messages.push(text.slice(0, 512));
  }
  return {id, ok: true, value, messages};
 });
}`

type greenhouseControlValidation struct {
	ID       string   `json:"id"`
	OK       bool     `json:"ok"`
	Value    string   `json:"value"`
	Messages []string `json:"messages"`
}

// greenhouseRejectionCanRescan reports whether a failed Greenhouse step may be
// read again for employer validation: Next was clicked and the step stayed,
// or Submit was clicked cleanly and no confirmation followed. Fill failures,
// identity and navigation errors, blocked pages and timeouts never qualify.
func greenhouseRejectionCanRescan(err error, result StepExecResult, submittedUnconfirmed bool) bool {
	if len(result.FieldsFailed) > 0 || len(result.FilledRefs) == 0 {
		return false
	}
	if submittedUnconfirmed {
		return result.Outcome == StepOutcomeSubmitted && result.Err == nil
	}
	return result.Outcome == StepOutcomeError && errors.Is(err, errGreenhouseStepUnchanged)
}

// greenhouseValidationCandidates returns the fact answers of this step that
// the executor filled into a control whose validation can be read reliably.
func greenhouseValidationCandidates(snap StepSnapshot, interp StepInterpretation, filledRefs []string) map[string]FieldResolution {
	filled := make(map[string]bool, len(filledRefs))
	for _, ref := range filledRefs {
		filled[ref] = true
	}
	out := map[string]FieldResolution{}
	for _, r := range interp.Fields {
		if !filled[r.Ref] || r.Source != SourceFact || r.factMeaning == "" || r.Action != ActionFill || r.Pending || r.Value == "" {
			continue
		}
		f, ok := snap.FieldByRef(r.Ref)
		if !ok || f.ControlID == "" || f.Truncated || datePartOf(f) != "" {
			continue
		}
		switch f.Type {
		case SnapTypeText, SnapTypeNumber, SnapTypeTextarea, SnapTypeSelect:
		default:
			continue
		}
		if f.InputType == "contenteditable" {
			continue
		}
		out[r.Ref] = r
	}
	return out
}

// greenhouseRejectedFactRefs performs the single read-only rescan and returns
// the refs whose filled fact answer the employer visibly rejected.
func (f *greenhouseRodFiller) greenhouseRejectedFactRefs(ctx context.Context, snap StepSnapshot, interp StepInterpretation, filledRefs []string) []string {
	candidates := greenhouseValidationCandidates(snap, interp, filledRefs)
	if len(candidates) == 0 || ctx.Err() != nil || f.page == nil {
		return nil
	}
	page := f.page.Context(ctx).Timeout(greenhouseValidationReadTimeout)
	if !f.destinationInApplication(currentPageURL(page)) {
		return nil
	}

	raw, err := page.Eval(jsScanFields, map[string]any{"includeAnsweredFields": true, "includeAnsweredRadios": true})
	if err != nil || raw == nil {
		return nil
	}
	var fields []formField
	if json.Unmarshal([]byte(raw.Value.String()), &fields) != nil {
		return nil
	}
	fresh := captureStepSnapshot(fields, nil, snap.Platform, snap.StepIndex, snap.StepTitle)
	var job linkedInJob
	if f.lazy != nil {
		job = f.lazy.job
	}
	scopeJobDependentFields(&fresh, job)

	planned := map[string]int{}
	for _, field := range snap.Fields {
		planned[field.ControlID]++
	}
	ids := make([]string, 0, len(candidates))
	refByID := map[string]string{}
	for ref := range candidates {
		old, _ := snap.FieldByRef(ref)
		if planned[old.ControlID] != 1 || !greenhouseSameControl(old, fresh, snap.Platform) {
			continue
		}
		refByID[old.ControlID] = ref
		ids = append(ids, old.ControlID)
	}
	if len(ids) == 0 {
		return nil
	}

	res, err := page.Eval(jsGreenhouseValidationRead, ids)
	if err != nil || res == nil || res.Value.Nil() {
		return nil
	}
	var reads []greenhouseControlValidation
	if json.Unmarshal([]byte(res.Value.JSON("", "")), &reads) != nil {
		return nil
	}
	var rejected []string
	for _, read := range reads {
		ref, ok := refByID[read.ID]
		if !ok || !read.OK || len(read.Messages) == 0 {
			continue
		}
		field, _ := snap.FieldByRef(ref)
		if !greenhouseHoldsPlannedValue(field, read.Value, candidates[ref].Value) || !greenhouseEmployerRejection(read.Messages) {
			continue
		}
		rejected = append(rejected, ref)
	}
	return rejected
}

// greenhouseSameControl requires exactly one fresh control with the same DOM
// id and question meaning. Help text is ignored because Greenhouse may render
// the error inside the field's helper area.
func greenhouseSameControl(old SnapField, fresh StepSnapshot, platform string) bool {
	matches := 0
	for _, field := range fresh.Fields {
		if field.ControlID != old.ControlID {
			continue
		}
		matches++
		meaning, before := field, old
		meaning.MaxChars, meaning.MinValue, meaning.MaxValue, meaning.StepValue, meaning.Pattern = old.MaxChars, old.MinValue, old.MaxValue, old.StepValue, old.Pattern
		meaning.HelpText, before.HelpText = "", ""
		if meaning.FieldSignature(platform) != before.FieldSignature(platform) {
			return false
		}
	}
	return matches == 1
}

func greenhouseHoldsPlannedValue(field SnapField, current, planned string) bool {
	if field.Type == SnapTypeSelect {
		return strings.Join(strings.Fields(current), " ") == strings.Join(strings.Fields(planned), " ")
	}
	return current == planned
}

func greenhouseEmployerRejection(messages []string) bool {
	for _, message := range messages {
		if reGreenhouseMissingValue.MatchString(message) {
			return false
		}
	}
	return true
}

// reportGreenhouseValidationRejections reads the failed step once and reports
// fact answers the employer visibly rejected. It never acts on the page.
func (b *Bot) reportGreenhouseValidationRejections(ctx context.Context, lazy *lazyDocGen, filler *greenhouseRodFiller, snap StepSnapshot, interp StepInterpretation, result StepExecResult) {
	if b.cfg.Knowledge == nil || filler == nil {
		return
	}
	rejected := filler.greenhouseRejectedFactRefs(ctx, snap, interp, result.FilledRefs)
	if len(rejected) == 0 {
		return
	}
	b.log.Debug().Int("step", snap.StepIndex).Int("rejected", len(rejected)).Msg("external_ats: employer validation rejected fact answers")
	b.reportValidation(ctx, lazy, snap, interp, rejected, result.FilledRefs)
}
