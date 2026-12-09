package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/go-rod/rod"
	"github.com/google/uuid"
	"github.com/user/jobifai/internal/recovery"
)

// Execution-only ownership capability. Model output cannot construct it.
type linkedInApplyLaunchWitness struct{ token string }
type linkedInApplyScopeStatus struct {
	Captured   bool   `json:"captured"`
	Clicked    bool   `json:"clicked"`
	Registered bool   `json:"registered"`
	Code       string `json:"code,omitempty"`
}

// Capture after the final fresh native CTA check, immediately before its one
// existing mouse click. This installs a passive completed-input witness only.
func beginLinkedInApplyLaunch(ctx context.Context, page *rod.Page, button *rod.Element, job linkedInJob) (*linkedInApplyLaunchWitness, error) {
	if page == nil || button == nil {
		return nil, recovery.Fail(recovery.InvalidScope, errLinkedInIdentity)
	}
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return nil, err
	}
	id := linkedInExpectedID(job.URL)
	if id == "" {
		return nil, nil
	}
	origin, err := url.Parse(job.URL)
	if err != nil || origin.Scheme != "https" || origin.Port() != "" || (origin.Hostname() != "linkedin.com" && origin.Hostname() != "www.linkedin.com") {
		// Extra generic scope authority is unavailable outside native LinkedIn.
		// Known native fixtures retain their existing independent resolver path.
		return nil, nil
	}
	company := job.Company
	if linkedInBadgeCompany(company) {
		company = ""
	}
	token := uuid.NewString()
	raw, err := button.Context(ctx).Timeout(3*time.Second).Eval(`(id,title,company,token)=>{
  const resolve=`+jsLinkedInResolve+`;
  const evidence=JSON.parse(resolve(id,false,false,title,company));
  if(!evidence.identity_verified||evidence.kind!=='native'||evidence.observed_id!==id||resolve(id,false,false,title,company,true)!==this)return JSON.stringify({code:'identity'});
  return (`+jsBeginLinkedInApplyLaunch+`)(this,id,title?(evidence.title||title):'',company?(evidence.company||company):'',token,resolve);
 }`, id, job.Title, company, token)
	if err != nil {
		return nil, err
	}
	var status linkedInApplyScopeStatus
	if err = json.Unmarshal([]byte(raw.Value.String()), &status); err != nil {
		return nil, err
	}
	if !status.Captured {
		if status.Code == "unavailable" {
			return nil, nil
		}
		return nil, linkedInApplyScopeError(status.Code)
	}
	return &linkedInApplyLaunchWitness{token: token}, nil
}

// False,nil means the root has not rendered yet; the existing readiness polls
// may call the trusted getter later. This performs no additional click/retry.
func finishLinkedInApplyLaunch(ctx context.Context, page *rod.Page, witness *linkedInApplyLaunchWitness) (bool, error) {
	if page == nil || witness == nil {
		return false, recovery.Fail(recovery.Stale, nil)
	}
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return false, err
	}
	raw, err := page.Context(ctx).Timeout(3*time.Second).Eval(jsFinishLinkedInApplyLaunch, witness.token)
	if err != nil {
		return false, err
	}
	var status linkedInApplyScopeStatus
	if err = json.Unmarshal([]byte(raw.Value.String()), &status); err != nil {
		return false, err
	}
	if status.Code != "" {
		return false, linkedInApplyScopeError(status.Code)
	}
	return status.Registered, nil
}
func clearLinkedInApplyScope(ctx context.Context, page *rod.Page) error {
	if page == nil {
		return nil
	}
	_, err := page.Context(ctx).Timeout(2 * time.Second).Eval(jsClearLinkedInApplyScope)
	return err
}
func linkedInApplyScopeError(code string) error {
	switch code {
	case "auth":
		return recovery.Fail(recovery.AuthRequired, nil)
	case "identity":
		return recovery.Fail(recovery.IdentityConflict, errLinkedInIdentity)
	case "stale":
		return recovery.Fail(recovery.Stale, nil)
	case "bounds":
		return recovery.Fail(recovery.BudgetExceeded, nil)
	default:
		return recovery.Fail(recovery.InvalidScope, fmt.Errorf("native application ownership: %s", code))
	}
}

const jsLinkedInApplyScopeHelpers = `
function linkedInScopeNormalize(value){return String(value||'').replace(/\s+/g,' ').trim().toLowerCase().replace(/[.,]\s*$/,'');}
function linkedInScopeVisible(el){
 if(!el||!el.isConnected)return false;
 for(let n=el;n;n=n.parentElement||(n.getRootNode&&n.getRootNode().host)){const s=getComputedStyle(n);if(n.hidden||n.inert||n.getAttribute('aria-hidden')==='true'||s.display==='none'||s.visibility==='hidden'||s.visibility==='collapse'||Number(s.opacity)===0)return false;}
 const r=el.getBoundingClientRect();return r.width>2&&r.height>2&&r.right>0&&r.left<innerWidth;
}
function linkedInScopeRouteID(){
 if(location.protocol!=='https:'||!['linkedin.com','www.linkedin.com'].includes(location.hostname)||location.port)return '';
 const actual=(location.pathname.match(/^\/jobs\/view\/(\d+)(?:\/|$)/)||[])[1]||'';
 const query=new URL(location.href).searchParams.getAll('currentJobId');
 if(query.length>1||query.length===1&&!/^\d+$/.test(query[0]))return '';
 if(actual)return !query.length||query[0]===actual?actual:'';
 return /^\/jobs\/search\/?$/.test(location.pathname)&&query.length===1?query[0]:'';
}
function linkedInScopeRoute(id,origin,path){
 return linkedInScopeRouteID()===id&&(!origin||location.origin===origin)&&(!path||location.pathname===path);
}
function linkedInScopeRoots(){return [...document.querySelectorAll('dialog,[role="dialog"],main,[role="main"]')];}
function linkedInScopeID(el){
 const explicit=el.getAttribute('data-job-id')||el.getAttribute('data-job-detail-id')||'';
 if(explicit)return explicit.replace(/^urn:li:(?:fsd_)?jobPosting:/,'');
 const urn=(el.getAttribute('data-entity-urn')||'').match(/^urn:li:(?:fsd_)?jobPosting:(\d+)$/);if(urn)return urn[1];
 const marker=(el.id||'').match(/^JobDetails_(?:ManageJobBanner|AboutTheJob)_(\d+)$/);if(marker)return marker[1];
 if(el.matches('a[href]')){try{const u=new URL(el.getAttribute('href'),location.href);if(u.protocol!=='https:'||u.username||u.password||u.port||!['linkedin.com','www.linkedin.com'].includes(u.hostname))return '';return (u.pathname.match(/^\/jobs\/view\/(\d+)(?:\/|$)/)||[])[1]||'';}catch(e){}}
 return '';
}
function linkedInScopeSubjectNodes(root){
 const elements=[root,...root.querySelectorAll('[data-job-id],[data-job-detail-id],[data-entity-urn],[id^="JobDetails_"],h1 a[href],h2 a[href],h3 a[href],[role="heading"] a[href]')];
 return elements.filter(el=>!el.closest('aside,nav,[role="complementary"],[role="navigation"],[role="banner"]'));
}
function linkedInScopeForeign(root,id){return linkedInScopeSubjectNodes(root).some(el=>{const observed=linkedInScopeID(el);return observed&&observed!==id;});}
function linkedInScopeHasSubject(root,id){return linkedInScopeSubjectNodes(root).some(el=>linkedInScopeID(el)===id);}
function linkedInScopeStaticText(el){
 const clone=el.cloneNode(true);clone.querySelectorAll('input,textarea,select,[contenteditable],script,style').forEach(n=>n.remove());
 const text=linkedInScopeNormalize(clone.textContent);return text.length<=400?text:'';
}
function linkedInScopeHeading(root,title,company){
 const expected=[title,company].map(linkedInScopeNormalize).filter(Boolean);if(!expected.length)return false;
 const named=[];
 if(root.getAttribute('aria-label'))named.push(linkedInScopeNormalize(root.getAttribute('aria-label')));
 for(const id of (root.getAttribute('aria-labelledby')||'').split(/\s+/).filter(Boolean)){
  const refs=[...document.querySelectorAll('[id]')].filter(el=>el.id===id);if(refs.length===1)named.push(linkedInScopeStaticText(refs[0]));
 }
 const headings=[...root.querySelectorAll('h1,h2,h3,h4,[role="heading"]')].filter(el=>linkedInScopeVisible(el)&&!el.closest('aside,nav,[role="complementary"],[role="navigation"],[role="banner"]'));
 named.push(...headings.slice(0,20).map(linkedInScopeStaticText));
 return named.some(text=>{
  const stripped=text.replace(/^(?:apply(?: to| for)?|application(?: to| for)?|job application(?: to| for)?)\s+/,'').replace(/\s+(?:job application|application)$/,'');
  if(expected.includes(text)||expected.includes(stripped))return true;
  const parts=stripped.split(/\s{0,}[|·]\s{0,}/).filter(Boolean);return parts.length===2&&parts.every(part=>expected.includes(part));
 });
}
function linkedInScopeAuth(root){
 if(root.querySelector('[id*="captcha" i],[class*="captcha" i],iframe[title*="captcha" i],iframe[src*="captcha" i]'))return true;
 return [...root.querySelectorAll('input')].some(el=>el.type==='password'||el.autocomplete==='one-time-code'||/\b(otp|one.?time|verification.?code|security.?code)\b/i.test([el.name,el.id,el.getAttribute('aria-label')].join(' ')))||[...root.querySelectorAll('h1,h2,h3,[role="heading"]')].some(el=>/^(?:sign in|log in|login|verify your|verification|security check|create an account)\b/i.test(linkedInScopeStaticText(el)));
}
function linkedInScopeUnrelated(root){
 const editable='input:not([type="hidden"]),textarea,select,[contenteditable="true"],[role="textbox"],[role="combobox"]';
 if([...root.querySelectorAll('aside,nav,header,[role="banner"],[role="navigation"],[role="complementary"],[data-testid*="messag" i],[data-automation*="messag" i],[class*="messaging" i]')].some(el=>el.querySelector(editable)))return true;
 return [...root.querySelectorAll('button,[role="button"]')].some(el=>/^(?:sign in|log in|register|send message|send email|save profile|delete account|change password|subscribe)(?:\b|$)/i.test(linkedInScopeNormalize(el.getAttribute('aria-label')||el.textContent)));
}
function linkedInScopeHasControls(root){
 if(root.querySelector('input:not([type="hidden"]),textarea,select,[contenteditable="true"],[role="textbox"],[role="combobox"],[role="radio"],[role="checkbox"]'))return true;
 return [...root.querySelectorAll('button,[role="button"]')].some(el=>linkedInScopeVisible(el)&&/^(?:continue|next|review(?: application)?|submit(?: application)?|send application)$/i.test(linkedInScopeNormalize(el.getAttribute('aria-label')||el.textContent)));
}
function linkedInScopeDetach(state){if(!state)return;if(state.button&&state.listener)for(const type of ['pointerdown','mousedown'])state.button.removeEventListener(type,state.listener,true);if(state.releaseListener)for(const type of ['pointerup','mouseup'])window.removeEventListener(type,state.releaseListener,true);}
function linkedInScopeClear(state){linkedInScopeDetach(state);delete window.__jobifaiLinkedInApplyOwnership;}
function linkedInScopeRecordedInside(state,root){return [...state.before].some(old=>old!==root&&root.contains(old));}
function linkedInScopeSource(button,id,title,company){
 const titleKey=linkedInScopeNormalize(title),companyKey=linkedInScopeNormalize(company);
 for(let root=button.parentElement,depth=0;root&&root!==document.body&&root!==document.documentElement&&depth<14;root=root.parentElement,depth++){
  const subjects=linkedInScopeSubjectNodes(root).filter(el=>linkedInScopeID(el)===id);if(!subjects.length||linkedInScopeForeign(root,id))continue;
  const headings=[...root.querySelectorAll('h1,h2,h3,[role="heading"],p')].filter(el=>!el.closest('dialog,[role="dialog"],form,aside,nav')&&linkedInScopeStaticText(el)===titleKey&&titleKey);
  const companies=[...root.querySelectorAll('[aria-label^="Company,"]')].filter(el=>!el.closest('dialog,[role="dialog"],form,aside,nav')&&linkedInScopeNormalize((el.getAttribute('aria-label')||'').replace(/^Company,\s{0,}/i,''))===companyKey&&companyKey);
  const heading=headings[0]||companies[0];if(!heading)continue;
  const subject=subjects[0];const text=heading.matches('[aria-label^="Company,"]')?linkedInScopeNormalize(heading.getAttribute('aria-label')):linkedInScopeStaticText(heading);
  return {root,subject,heading,text};
 }
 return null;
}
function linkedInScopeSourceCurrent(state){
 const s=state.source;if(!s||!s.root.isConnected||!s.subject.isConnected||!s.heading.isConnected||!s.root.contains(s.subject)||!s.root.contains(s.heading)||linkedInScopeID(s.subject)!==state.id||linkedInScopeForeign(s.root,state.id))return false;
 const text=s.heading.matches('[aria-label^="Company,"]')?linkedInScopeNormalize(s.heading.getAttribute('aria-label')):linkedInScopeStaticText(s.heading);
 return text===s.text;
}
`

const jsBeginLinkedInApplyLaunch = `(button,id,title,company,token,resolve)=>{` + jsLinkedInApplyScopeHelpers + `
 const old=window.__jobifaiLinkedInApplyOwnership;linkedInScopeClear(old);
 if(!linkedInScopeRoute(id)||!button.isConnected||!linkedInScopeVisible(button))return JSON.stringify({code:'identity'});
 const roots=linkedInScopeRoots();if(roots.length>64)return JSON.stringify({code:'bounds'});
 const source=linkedInScopeSource(button,id,title,company);if(!source)return JSON.stringify({code:'unavailable'});
 const state={token,id,title,company,origin:location.origin,path:location.pathname,source,button,before:new Set(roots),scope:null,clicked:false,capturedAt:performance.now(),failure:''};
 state.listener=event=>{
  if(!event.isTrusted||event.button!==0||!event.composedPath().includes(button)||!linkedInScopeRoute(id,state.origin,state.path)||!linkedInScopeSourceCurrent(state))return;
  if(resolve(id,false,false,title,company,true)!==button)return;
  const current=linkedInScopeRoots();if(current.length>64){state.failure='bounds';return;}
  state.before=new Set(current);state.down={x:event.clientX,y:event.clientY,pointer:event.pointerId};
  for(const type of ['pointerdown','mousedown'])button.removeEventListener(type,state.listener,true);
 };
 state.releaseListener=event=>{
  if(!state.down||!event.isTrusted||event.button!==0)return;
  const same=event.clientX===state.down.x&&event.clientY===state.down.y&&(event.pointerId===undefined||state.down.pointer===undefined||event.pointerId===state.down.pointer);
  if(!same){state.failure='stale';state.down=null;linkedInScopeDetach(state);return;}
  if(!linkedInScopeRoute(id,state.origin,state.path)||!linkedInScopeSourceCurrent(state)){state.failure='identity';state.down=null;linkedInScopeDetach(state);return;}
  state.clicked=true;state.clickedAt=performance.now();state.down=null;linkedInScopeDetach(state);
 };
 for(const type of ['pointerdown','mousedown'])button.addEventListener(type,state.listener,{capture:true,passive:true});
 for(const type of ['pointerup','mouseup'])window.addEventListener(type,state.releaseListener,{capture:true,passive:true});
 Object.defineProperty(window,'__jobifaiLinkedInApplyOwnership',{value:state,writable:true,configurable:true});
 return JSON.stringify({captured:true,clicked:false,registered:false});
}`

// Use this getter instead of the unqualified unique-role-dialog fallback. It
// never performs browser actions or reads current applicant input contents.
const jsLinkedInApplyScopeGetter = jsLinkedInApplyScopeHelpers + `
function verifiedStandaloneLinkedInApplyScope(){
 if(window.__jobifaiLinkedInApplyOwnership)return null;
 const id=linkedInScopeRouteID();if(!id)return null;
 const dialogs=[...document.querySelectorAll('dialog,[role=dialog]')].filter(linkedInScopeVisible);if(dialogs.length!==1)return null;
 const root=dialogs[0];if(!linkedInScopeHasSubject(root,id)||linkedInScopeForeign(root,id)||linkedInScopeAuth(root)||linkedInScopeUnrelated(root)||!linkedInScopeHasControls(root))return null;
 const headers=[...document.querySelectorAll('[data-job-id],[data-job-detail-id],[data-entity-urn]')].filter(el=>!el.closest('dialog,[role=dialog],aside,nav')&&linkedInScopeID(el)===id&&linkedInScopeVisible(el));
 const unique=headers.filter(el=>!headers.some(other=>other!==el&&el.contains(other)));if(unique.length!==1)return null;
 const header=unique[0],companies=[...header.querySelectorAll('[aria-label^="Company,"],.job-details-jobs-unified-top-card__company-name,.jobs-unified-top-card__company-name')].filter(el=>!el.closest('dialog,[role=dialog],aside,nav')&&linkedInScopeVisible(el));
 const companyNames=[...new Set(companies.map(el=>linkedInScopeNormalize((el.getAttribute('aria-label')||el.textContent||'').replace(/^Company,\s*/i,''))).filter(Boolean))];
 const titles=[...header.querySelectorAll('h1,h2,[role=heading]')].filter(el=>!el.closest('dialog,[role=dialog],aside,nav')&&linkedInScopeVisible(el)).map(linkedInScopeStaticText).filter(Boolean);
 if(companyNames.length!==1||titles.length!==1)return null;
 return linkedInScopeHeading(root,titles[0],companyNames[0])?root:null;
}
function registeredLinkedInApplyScope(){
 const state=window.__jobifaiLinkedInApplyOwnership;if(!state||state.failure)return null;
 if(!linkedInScopeRoute(state.id,state.origin,state.path)){state.failure='identity';state.scope=null;return null;}
 if(state.source&&state.source.subject.isConnected&&linkedInScopeID(state.source.subject)!==state.id){state.failure='identity';state.scope=null;return null;}
 if(!state.clicked){if(performance.now()-state.capturedAt>15000)linkedInScopeClear(state);return null;}
 const all=linkedInScopeRoots();if(all.length>64){state.failure='bounds';state.scope=null;return null;}
 const fresh=all.filter(el=>!state.before.has(el)&&linkedInScopeVisible(el));
 const matching=fresh.filter(el=>linkedInScopeHeading(el,state.title,state.company));
 const related=matching.filter(el=>!linkedInScopeRecordedInside(state,el));
 if(!related.length&&matching.some(el=>linkedInScopeRecordedInside(state,el))){state.failure='foreign';state.scope=null;return null;}
 if(related.some(linkedInScopeAuth)){state.failure='auth';state.scope=null;return null;}
 if(related.some(el=>linkedInScopeForeign(el,state.id))){state.failure='identity';state.scope=null;return null;}
 const replacement=!!state.scope&&!state.scope.isConnected;
 let candidates=related.filter(el=>!linkedInScopeUnrelated(el)&&linkedInScopeHasControls(el)&&!linkedInScopeForeign(el,state.id));
 candidates=candidates.filter(el=>!(el.matches('main,[role="main"]')&&candidates.some(other=>other!==el&&el.contains(other)&&other.matches('dialog,[role="dialog"]'))));
 candidates=candidates.filter(el=>!candidates.some(other=>other!==el&&other.matches('dialog,[role="dialog"]')&&el.matches('dialog,[role="dialog"]')&&other.contains(el)));
 if(candidates.length>1){state.failure='ambiguous';state.scope=null;return null;}
 if(state.scope&&state.scope.isConnected){
  if(linkedInScopeRecordedInside(state,state.scope)){state.failure='foreign';state.scope=null;return null;}
  if(!linkedInScopeVisible(state.scope)||linkedInScopeAuth(state.scope)||linkedInScopeUnrelated(state.scope)||linkedInScopeForeign(state.scope,state.id)||!linkedInScopeHasControls(state.scope)){state.failure=linkedInScopeAuth(state.scope)?'auth':'stale';state.scope=null;return null;}
  if(!linkedInScopeSourceCurrent(state)&&!linkedInScopeHasSubject(state.scope,state.id)){state.failure='identity';state.scope=null;return null;}
  if(candidates.length&&candidates[0]!==state.scope){state.failure='ambiguous';state.scope=null;return null;}
  return state.scope;
 }
 if(!replacement&&performance.now()-state.clickedAt>15000){linkedInScopeClear(state);return null;}
 if(candidates.length!==1)return null;
 const root=candidates[0];
 if(replacement&&!linkedInScopeHasSubject(root,state.id)){state.failure='stale';state.scope=null;return null;}
 if(!linkedInScopeSourceCurrent(state)&&!linkedInScopeHasSubject(root,state.id)){state.failure='identity';state.scope=null;return null;}
 state.scope=root;return root;
}
`
const jsFinishLinkedInApplyLaunch = `(token)=>{` + jsLinkedInApplyScopeGetter + `
 const state=window.__jobifaiLinkedInApplyOwnership;if(!state||state.token!==token)return JSON.stringify({code:'stale'});
 const root=registeredLinkedInApplyScope();
 return JSON.stringify({captured:true,clicked:state.clicked,registered:!!root,code:state.failure||''});
}`
const jsClearLinkedInApplyScope = `()=>{` + jsLinkedInApplyScopeHelpers + `linkedInScopeClear(window.__jobifaiLinkedInApplyOwnership);}`
