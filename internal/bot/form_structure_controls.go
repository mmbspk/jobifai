package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func fillRecoveredFormControl(ctx context.Context, page *rod.Page, field SnapField, value string, profile *domain.ResumeProfile) FieldFillResult {
	if field.BrowserField == nil || field.BrowserField.Recovered == nil {
		return FieldFillResult{Err: recovery.Fail(recovery.InvalidPlan, nil)}
	}
	binding := field.BrowserField.Recovered
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := verifyEducationBinding(ctx, page, field, profile); err != nil {
		return FieldFillResult{Err: err}
	}
	target, err := recoveredFormElement(ctx, page, binding, binding.field.Ref)
	if err != nil {
		return FieldFillResult{Err: err}
	}
	switch binding.selection.Kind {
	case "text", "textarea":
		input := target
		if binding.field.Proxy != "" {
			input, err = recoveredFormElement(ctx, page, binding, binding.field.Proxy)
		}
		if err == nil {
			err = typeRecoveredFormText(ctx, page, input, value)
		}
	case "radio", "checkbox":
		var chosen []string
		if binding.selection.Kind == "radio" {
			for _, ref := range binding.selection.Options {
				if strings.EqualFold(normalizeLabel(binding.nodes[ref].Label), normalizeLabel(value)) {
					chosen = append(chosen, ref)
				}
			}
			if len(chosen) != 1 {
				return FieldFillResult{Err: recovery.Fail(recovery.InvalidPlan, nil)}
			}
		} else if len(binding.selection.Options) == 0 {
			switch strings.ToLower(strings.TrimSpace(value)) {
			case "yes", "true", strings.ToLower(binding.field.Label):
				chosen = []string{binding.field.Ref}
			case "no", "false":
			default:
				return FieldFillResult{Err: recovery.Fail(recovery.InvalidPlan, nil)}
			}
		} else {
			labels, ok := checkboxSelections(field, value)
			if !ok {
				return FieldFillResult{Err: recovery.Fail(recovery.InvalidPlan, nil)}
			}
			for _, label := range labels {
				for _, ref := range binding.selection.Options {
					if strings.EqualFold(normalizeLabel(binding.nodes[ref].Label), normalizeLabel(label)) {
						chosen = append(chosen, ref)
					}
				}
			}
			if len(chosen) != len(labels) {
				return FieldFillResult{Err: recovery.Fail(recovery.InvalidPlan, nil)}
			}
		}
		choices := binding.selection.Options
		if len(choices) == 0 {
			choices = []string{binding.field.Ref}
		}
		selected := map[string]bool{}
		for _, r := range chosen {
			selected[r] = true
		}
		for _, ref := range choices {
			control, e := recoveredFormElement(ctx, page, binding, ref)
			if e != nil {
				err = e
				break
			}
			state, e := control.Eval(`()=>this.getAttribute('aria-checked')==='true'||!!this.checked||[...this.querySelectorAll('input')].some(el=>el.checked)`)
			if e != nil {
				err = e
				break
			}
			if state.Value.Bool() != selected[ref] {
				if e = clickRecoveredFormElement(ctx, page, binding, ref); e != nil {
					err = e
					break
				}
			}
		}
	case "select", "typeahead":
		var chosen []string
		for _, ref := range binding.selection.Options {
			if strings.EqualFold(normalizeLabel(binding.nodes[ref].Label), normalizeLabel(value)) {
				chosen = append(chosen, ref)
			}
		}
		if len(chosen) != 1 {
			return FieldFillResult{Err: recovery.Fail(recovery.InvalidPlan, nil)}
		}
		if binding.field.Tag == "select" {
			if err = checkRecoveryBrowserGuard(ctx); err != nil {
				return FieldFillResult{Err: err}
			}
			if err = recovery.ReserveActions(ctx, 1); err != nil {
				return FieldFillResult{Err: err}
			}
			_, err = target.Context(ctx).Eval(`value=>{const options=[...this.options].filter(o=>!o.disabled&&o.textContent.trim().toLowerCase()===value.trim().toLowerCase());if(options.length!==1)return false;Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype,'value').set.call(this,options[0].value);this.dispatchEvent(new Event('input',{bubbles:true}));this.dispatchEvent(new Event('change',{bubbles:true}));return true;}`, value)
			break
		}
		input := target
		if binding.field.Proxy != "" {
			input, err = recoveredFormElement(ctx, page, binding, binding.field.Proxy)
		}
		if err == nil && (binding.selection.Kind == "typeahead" || binding.field.Tag == "input" || binding.field.Type == "contenteditable" || binding.field.Proxy != "") {
			err = typeRecoveredFormText(ctx, page, input, value)
		} else if err == nil {
			err = clickRecoveredFormElement(ctx, page, binding, binding.field.Ref)
		}
		if err == nil {
			for {
				_, err = recoveredFormElement(ctx, page, binding, chosen[0])
				if err == nil {
					break
				}
				select {
				case <-ctx.Done():
					return FieldFillResult{Err: recovery.Fail(recovery.NoProgress, ctx.Err())}
				case <-time.After(100 * time.Millisecond):
				}
			}
			err = clickRecoveredFormElement(ctx, page, binding, chosen[0])
		}
	default:
		err = recovery.Fail(recovery.InvalidPlan, nil)
	}
	if err != nil {
		return FieldFillResult{Err: err}
	}
	if err = verifyRecoveredFormAccepted(ctx, page, binding, value); err != nil {
		return FieldFillResult{Err: err}
	}
	if err = verifyEducationBinding(ctx, page, field, profile); err != nil {
		return FieldFillResult{Err: err}
	}
	if binding.run != nil {
		binding.run.mu.Lock()
		binding.accepted, binding.value = true, value
		binding.run.mu.Unlock()
	} else {
		binding.accepted, binding.value = true, value
	}
	return FieldFillResult{Filled: true}
}
func recoveredFormElement(ctx context.Context, page *rod.Page, b *recoveredFormBinding, ref string) (*rod.Element, error) {
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return nil, err
	}
	n, ok := b.nodes[ref]
	if !ok {
		return nil, recovery.Fail(recovery.InvalidPlan, nil)
	}
	el, err := page.Context(ctx).Timeout(time.Second).ElementByJS(rod.Eval(jsRecoveredFormTarget, b.adapter.observation.Epoch, ref, n))
	if err != nil {
		return nil, recovery.Fail(recovery.Stale, err)
	}
	return el, nil
}
func typeRecoveredFormText(ctx context.Context, page *rod.Page, el *rod.Element, value string) error {
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return err
	}
	if err := recovery.ReserveActions(ctx, 1); err != nil {
		return err
	}
	ok, err := el.Context(ctx).Eval(`()=>{
  if(this.disabled||this.readOnly)return false;
  this.scrollIntoView({block:'nearest',behavior:'instant'});this.focus();
  if(this.isContentEditable){const range=this.ownerDocument.createRange();range.selectNodeContents(this);const selection=this.ownerDocument.defaultView.getSelection();selection.removeAllRanges();selection.addRange(range);return true;}
  if(this.tagName==='INPUT'||this.tagName==='TEXTAREA'){this.select();return true;}
  return false;
 }`)
	if err != nil {
		return err
	}
	if !ok.Value.Bool() {
		return recovery.Fail(recovery.InvalidPlan, nil)
	}
	focused, focusErr := el.Context(ctx).Eval(`()=>{const root=this.getRootNode(),active=root.activeElement||this.ownerDocument.activeElement;return this.isConnected&&(active===this||this.isContentEditable&&this.contains(active));}`)
	if focusErr != nil {
		return focusErr
	}
	if focused == nil || !focused.Value.Bool() {
		return recovery.Fail(recovery.Stale, nil)
	}
	if err = checkRecoveryBrowserGuard(ctx); err != nil {
		return err
	}
	if err = (proto.InputInsertText{Text: value}).Call(page.Context(ctx)); err != nil {
		return err
	}
	_, err = el.Context(ctx).Eval(`()=>this.blur()`)
	return err
}
func clickRecoveredFormElement(ctx context.Context, page *rod.Page, b *recoveredFormBinding, ref string) error {
	el, err := recoveredFormElement(ctx, page, b, ref)
	if err != nil {
		return err
	}
	if _, err = el.Context(ctx).Eval(`()=>this.scrollIntoView({block:'nearest',behavior:'instant'})`); err != nil {
		return err
	}
	point, err := recoveredFormClickPoint(ctx, page, el)
	if err != nil {
		return err
	}
	if err = moveBoundedMouse(ctx, page, *point); err != nil {
		return err
	}
	fresh, err := recoveredFormElement(ctx, page, b, ref)
	if err != nil {
		return err
	}
	same, err := el.Context(ctx).Eval(`(epoch,ref,expected)=>this===(`+jsRecoveredFormTarget+`)(epoch,ref,expected)`, b.adapter.observation.Epoch, ref, b.nodes[ref])
	if err != nil || same == nil || !same.Value.Bool() {
		return recovery.Fail(recovery.Stale, err)
	}
	_, err = recoveredFormClickPoint(ctx, page, fresh)
	if err != nil {
		return err
	}
	if _, err = recoveredFormElement(ctx, page, b, ref); err != nil {
		return err
	}
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return err
	}
	if err := recovery.ReserveActions(ctx, 1); err != nil {
		return err
	}
	fresh, err = recoveredFormElement(ctx, page, b, ref)
	if err != nil {
		return err
	}
	point, err = recoveredFormClickPoint(ctx, page, fresh)
	if err != nil {
		return err
	}
	safe, err := fresh.Context(ctx).Eval(`()=>!this.matches('a,input[type=submit],input[type=reset],input[type=file],button[type=submit],button[type=reset],button:not([type])')&&!this.querySelector('a,input[type=submit],input[type=reset],input[type=file],button[type=submit],button[type=reset],button:not([type])')`)
	if err != nil {
		return err
	}
	if safe == nil || !safe.Value.Bool() {
		return recovery.Fail(recovery.InvalidPlan, nil)
	}
	return clickBoundedMouse(ctx, page, *point)
}
func verifyRecoveredFormAccepted(ctx context.Context, page *rod.Page, b *recoveredFormBinding, value string) error {
	// The registry keeps element identities, while every semantic label, option
	// and ownership relation is rechecked against the fresh rendered control.
	el, err := recoveredFormElement(ctx, page, b, b.field.Ref)
	if err != nil {
		return err
	}
	checkedLabels := []string{}
	if b.selection.Kind == "checkbox" && len(b.selection.Options) > 0 {
		checkbox := SnapField{Type: SnapTypeCheckbox}
		for _, ref := range b.selection.Options {
			checkbox.Options = append(checkbox.Options, b.nodes[ref].Label)
		}
		var ok bool
		checkedLabels, ok = checkboxSelections(checkbox, value)
		if !ok {
			return recovery.Fail(recovery.InvalidPlan, nil)
		}
	}
	result, err := el.Context(ctx).Eval(`(kind,value,refs,checkedLabels)=>{
  const r=window.__jobifaiFormRecovery,normalize=s=>String(s||'').replace(/\s+/g,' ').trim().toLowerCase();
  const valid=el=>!!el&&el.getAttribute('aria-invalid')!=='true'&&(!el.checkValidity||el.checkValidity());
  if(!valid(this))return false;
  if(kind==='text'||kind==='textarea'){const proxy=r.describe(this).proxy;const input=proxy?r.elements.find(el=>r.refs.get(el)===proxy):this;if(!valid(input))return false;if(!input.isContentEditable)return input.value===value;
   // A single line must also be exactly what the editor shows.
   return input.textContent===value&&(/[\r\n]/.test(value)||String(input.innerText||'').replace(/\n+$/,'')===value);}
  const options=refs.map(ref=>r.elements.find(el=>r.refs.get(el)===ref));if(options.some(el=>!el))return false;
  if(options.some(el=>{const proxy=r.describe(el).proxy;return !valid(el)||proxy&&!valid(r.elements.find(n=>r.refs.get(n)===proxy));}))return false;
  const checked=el=>el.getAttribute('aria-checked')==='true'||!!el.checked||[...el.querySelectorAll('input')].some(n=>n.checked);
  if(kind==='radio')return options.filter(checked).length===1&&options.some(el=>checked(el)&&normalize(r.describe(el).label)===normalize(value));
  if(kind==='checkbox'){
   if(!options.length){const wanted=['yes','true',normalize(r.describe(this).label)].includes(normalize(value));return checked(this)===wanted;}
   const labels=checkedLabels.map(normalize);
   return options.every(el=>checked(el)===labels.includes(normalize(r.describe(el).label)));
  }
  if(kind==='select'||kind==='typeahead'){
   if(this.tagName==='SELECT')return this.selectedOptions.length===1&&normalize(this.selectedOptions[0].textContent)===normalize(value);
   const proxy=r.describe(this).proxy;const input=proxy?r.elements.find(el=>r.refs.get(el)===proxy):this;
   const selected=options.filter(el=>el.getAttribute('aria-selected')==='true');
   const retained=valid(input)&&normalize(input.value||input.textContent)===normalize(value);
   const closed=this.getAttribute('aria-expanded')==='false'||!options.some(r.visible);
   return retained&&closed&&(selected.length===0||selected.length===1&&normalize(r.describe(selected[0]).label)===normalize(value));
  }
  return false;
 }`, b.selection.Kind, value, b.selection.Options, checkedLabels)
	if err != nil {
		return err
	}
	if result == nil || !result.Value.Bool() {
		return recovery.Fail(recovery.NoProgress, fmt.Errorf("recovered control did not accept requested value"))
	}
	return nil
}

func recoveredFormClickPoint(ctx context.Context, page *rod.Page, el *rod.Element) (*proto.Point, error) {
	nested, err := el.Context(ctx).Eval(`()=>this.ownerDocument!==document`)
	if err != nil {
		return nil, err
	}
	if nested.Value.Bool() {
		return el.Context(ctx).Interactable()
	}
	return adaptiveTypeaheadClickPoint(ctx, page, el)
}
