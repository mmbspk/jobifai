package bot

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/recovery"
)

type formRecoveryPreflight struct {
	ExcludedKnown   []int `json:"excluded_known"`
	ScopeFound      bool  `json:"scope_found"`
	Auth            bool  `json:"auth"`
	Unknown         bool  `json:"unknown"`
	RequiredUnknown bool  `json:"required_unknown"`
	Truncated       bool  `json:"truncated"`
}

// This probe contains control coverage flags only. Decorative content and
// option catalogues cannot make a fully known legacy form require recovery.
const jsFormRecoveryPreflight = `(known,preserveNativePrefill)=>{` + jsLinkedInApplyContainerFn + `
 let scope=resolveApplyFormContainer();
 if(!scope&&isNativeSeekApplyPage()){const mains=[...document.querySelectorAll('main,[role=main]')].filter(el=>{const r=el.getBoundingClientRect();return r.width&&r.height;});if(mains.length===1&&mains[0].querySelector('h1,h2,h3'))scope=mains[0];}
 const out={scope_found:!!scope,auth:false,unknown:false,required_unknown:false,truncated:false,excluded_known:[]};if(!scope)return JSON.stringify(out);
 const visible=el=>{for(let p=el;p;p=p.parentElement){const s=getComputedStyle(p);if(p.hidden||p.inert||p.getAttribute('aria-hidden')==='true'||s.display==='none'||s.visibility==='hidden')return false;}const r=el.getBoundingClientRect();return r.width>0&&r.height>0;};
 const controls=allInDOM(scope,'input,textarea,select,[contenteditable=true],[role=textbox],[role=combobox],[role=radio],[role=checkbox],[role=switch],[role=slider],[role=spinbutton],[role=listbox]');
 if(controls.length>4096){out.truncated=true;return JSON.stringify(out);}
 const nativeText=controls.filter(el=>el.matches('input,textarea')&&!['hidden','file','radio','checkbox','submit','button','reset','image'].includes(el.type)&&visible(el));
 const matchesKnown=(f,el)=>f.id&&f.id===el.id||(f.options||[]).some(o=>o.id&&o.id===el.id)||f.name&&f.name===el.name&&['radio','checkbox'].includes(el.type)||!f.id&&f.type==='text'&&nativeText[f.index]===el;
 const isKnown=el=>(known||[]).some(f=>matchesKnown(f,el));
 const requiredCaption=el=>{
  const ids=(el.getAttribute('aria-labelledby')||'').split(/\s+/).filter(Boolean);
  const captions=ids.flatMap(id=>allInDOM(scope,'[id]').filter(n=>n.id===id));
  if(el.id)captions.push(...allInDOM(scope,'label').filter(n=>n.htmlFor===el.id));
  const legend=el.closest('fieldset')?.querySelector('legend');if(legend)captions.push(legend);
  return captions.some(n=>visible(n)&&/\*\s*$|\brequired\b/i.test(n.textContent||''));
 };
 for(const el of controls){
  if(!visible(el)||el.disabled||el.readOnly||el.getAttribute('aria-disabled')==='true'||['hidden','file','submit','button','reset','image'].includes(el.type))continue;
  if(el.type==='password'||el.autocomplete==='one-time-code'){out.auth=true;continue;}
  if(isOptionalLinkedInTopChoiceControl(el)||/^(resume-method|coverLetter-method|document-select-)/.test(el.name||'')||el.id==='follow-company-checkbox'||isKnown(el)||preserveNativePrefill&&isCurrentNativePrefill(el,scope))continue;
  const parent=el.parentElement?.closest('[contenteditable=true],[role=textbox],[role=combobox],[role=radio],[role=checkbox]');
  if(parent&&scope.contains(parent))continue;
  if(el.matches('[role=listbox]')&&el.id&&controls.some(owner=>(owner.getAttribute('aria-controls')||'').split(/\s+/).includes(el.id)))continue;
  if(el.matches('[role=textbox],[role=combobox],[role=radio],[role=checkbox]')){
   const proxies=[...el.querySelectorAll('input,select,textarea')];
   if(proxies.length===1&&proxies[0].type==='file'&&isKnown(proxies[0]))continue;
   if(proxies.length===1&&preserveNativePrefill&&isCurrentNativePrefill(proxies[0],scope))continue;
   if(proxies.length===1&&isKnown(proxies[0])){
    const ids=(el.getAttribute('aria-labelledby')||'').split(/\s+/).filter(Boolean);
    const captions=ids.flatMap(id=>allInDOM(scope,'[id]').filter(n=>n.id===id));
    const label=String(el.getAttribute('aria-label')||(captions.length===1?captions[0].textContent:'')).replace(/\s+/g,' ').trim();
    const matches=(known||[]).some(f=>f.id===proxies[0].id&&String(f.question||'').replace(/\s+/g,' ').trim()===label||(f.options||[]).some(o=>o.id===proxies[0].id&&String(o.label||'').trim()===label));
    if(!ids.length&&!label||captions.length<=1&&matches)continue;
   }
  }
  out.unknown=true;
  const children=[...el.querySelectorAll('input,select,textarea')];
  (known||[]).forEach((field,index)=>{if(children.some(child=>matchesKnown(field,child))&&!out.excluded_known.includes(index))out.excluded_known.push(index);});
  if(el.required||el.getAttribute('aria-required')==='true'||el.closest('[aria-required=true]')||el.querySelector('[required],[aria-required=true]')||el.closest('fieldset')?.querySelector('[required],[aria-required=true]')||requiredCaption(el))out.required_unknown=true;
 }
 return JSON.stringify(out);
}`

func probeFormRecovery(ctx context.Context, page *rod.Page, known []formField, preserve bool) (formRecoveryPreflight, error) {
	var out formRecoveryPreflight
	if err := ctx.Err(); err != nil {
		return out, err
	}
	value, err := page.Context(ctx).Timeout(3*time.Second).Eval(jsFormRecoveryPreflight, known, preserve)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(value.Value.String()), &out); err != nil {
		return out, err
	}
	if out.Auth {
		return out, recovery.Fail(recovery.AuthRequired, nil)
	}
	if out.Truncated {
		return out, recovery.Fail(recovery.BudgetExceeded, nil)
	}
	return out, nil
}

func optionalFormRecoveryFailure(err error) bool {
	if recovery.Recoverable(err) || recovery.ErrorCode(err) == recovery.Exhausted || recovery.ErrorCode(err) == recovery.ProviderFailed {
		return true
	}
	var failure *recovery.Error
	// A projection bound is different from exhausted shared actions or billing.
	if errors.As(err, &failure) {
		var diagnostic struct {
			Kind string `json:"kind"`
		}
		return json.Unmarshal(failure.Diagnostic, &diagnostic) == nil && diagnostic.Kind == "form_capture_bound"
	}
	return false
}
