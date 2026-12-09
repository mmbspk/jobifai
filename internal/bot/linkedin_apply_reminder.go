package bot

import (
	"context"
	"time"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/browser"
	"github.com/user/jobifai/internal/recovery"
)

// The educational native reminder has no applicant fields or submission
// action. Its fresh launch witness authorizes one continuation of that same
// application, never a different listing or a security/authentication gate.
func (b *Bot) continueLinkedInReminder(ctx context.Context, page *rod.Page, job linkedInJob) (bool, error) {
	if page == nil {
		return false, recovery.Fail(recovery.InvalidScope, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	page = page.Context(ctx)
	probe, err := page.Eval(jsLinkedInReminderControl, job.ID, job.Title, job.Company, true, false)
	if err != nil {
		return false, err
	}
	if probe == nil || !probe.Value.Bool() {
		return false, nil
	}
	check := func() error {
		if err := checkRecoveryBrowserGuard(ctx); err != nil {
			return err
		}
		if b.stopped(ctx) {
			return context.Canceled
		}
		if err := b.checkAdaptiveSideEffect(); err != nil {
			return err
		}
		state, err := browser.PageLoginState(page, "linkedin")
		if err != nil {
			return err
		}
		if state != browser.LoginStateYes {
			return recovery.Fail(recovery.AuthRequired, nil)
		}
		return nil
	}
	if err := check(); err != nil {
		return false, err
	}
	button, err := page.ElementByJS(rod.Eval(jsLinkedInReminderControl, job.ID, job.Title, job.Company, false, true))
	if err != nil {
		return false, recovery.Fail(recovery.Stale, err)
	}
	if _, err := button.Eval(`()=>this.scrollIntoView({block:'nearest',behavior:'instant'})`); err != nil {
		return false, err
	}
	point, err := linkedInNativeClickPoint(ctx, button)
	if err != nil {
		return false, err
	}
	if err := moveBoundedMouse(ctx, page, *point); err != nil {
		return false, err
	}
	if err := check(); err != nil {
		return false, err
	}
	point, err = linkedInNativeClickPoint(ctx, button)
	if err != nil {
		return false, err
	}
	fresh, err := button.Eval(`(id,title,company)=>this===(`+jsLinkedInReminderControl+`)(id,title,company,false,true)`, job.ID, job.Title, job.Company)
	if err != nil || fresh == nil || !fresh.Value.Bool() {
		return false, recovery.Fail(recovery.Stale, err)
	}
	if err := recovery.ReserveActions(ctx, 1); err != nil {
		return false, err
	}
	if err := clickBoundedMouse(ctx, page, *point); err != nil {
		return false, err
	}
	b.log.Info().Msg("linkedin: continued verified native application reminder")
	return true, nil
}

const jsLinkedInReminderControl = `(id,title,company,capture,target)=>{` + jsLinkedInApplyScopeHelpers + `
 const state=window.__jobifaiLinkedInApplyOwnership;
 if(!state||state.failure||!state.clicked||state.id!==id||linkedInScopeNormalize(state.title)!==linkedInScopeNormalize(title)||linkedInScopeNormalize(state.company)!==linkedInScopeNormalize(company)||!linkedInScopeRoute(id,state.origin,state.path)||!linkedInScopeSourceCurrent(state)||performance.now()-state.clickedAt>15000)return false;
 const dialogs=[...document.querySelectorAll('dialog[open],[role=dialog]')].filter(linkedInScopeVisible);
 if(dialogs.length!==1||state.before.has(dialogs[0]))return false;
 const root=dialogs[0],norm=s=>linkedInScopeNormalize(s).replace(/[’]/g,"'").replace(/\s+([.,])/g,'$1').trim();
 const headings=[...root.querySelectorAll('h1,h2,h3,[role=heading]')].filter(linkedInScopeVisible).filter(el=>!(el.getAttribute('data-testid')==='toasts-title'&&norm(el.textContent)==='0 notifications'&&el.parentElement.tagName==='SECTION'&&el.parentElement.children.length===1)).map(el=>norm(el.textContent));
 const paragraphs=[...root.querySelectorAll('p')].filter(linkedInScopeVisible).map(el=>norm(el.textContent));
 const expected=["research the company","before you apply, review the employer's official website and social media accounts to make sure you feel confident about them","report suspicious jobs","if a job requests sensitive information like credit card numbers, bank details, or asks you to make a purchase during the application process, report it"];
 if(JSON.stringify(headings)!==JSON.stringify(['job search safety reminder'])||JSON.stringify(paragraphs)!==JSON.stringify(expected)||root.querySelector('input,select,textarea,[contenteditable=true],[role=alert],iframe')||linkedInScopeForeign(root,id))return false;
 const buttons=[...root.querySelectorAll('button,a,[role=button]')].filter(linkedInScopeVisible).filter(el=>!(el.tagName==='A'&&el.closest('p')&&norm(el.textContent)==='report it')),labels=buttons.map(el=>norm(el.getAttribute('aria-label')||el.textContent));
 if(labels.length!==3||[...labels].sort().join('|')!==['continue applying','dismiss','review job post'].sort().join('|'))return false;
 const primary=buttons[labels.indexOf('continue applying')];
 if(primary.disabled||primary.getAttribute('aria-disabled')==='true'||primary.closest('form'))return false;
 if(primary.tagName==='A'){
  let url;try{url=new URL(primary.getAttribute('href'),location.href)}catch{return false;}
  if(url.origin!==state.origin||url.pathname!==state.path||url.username||url.password||url.port||url.hash||url.searchParams.get('applicantTrackingSystemName')!=='LinkedIn'||norm(url.searchParams.get('companyName'))!==norm(company))return false;
  if([...url.searchParams.keys()].some(key=>!['companyName','trackingId','applicantTrackingSystemName'].includes(key)||url.searchParams.getAll(key).length!==1))return false;
 }else if(primary.tagName!=='BUTTON'||primary.type!=='button')return false;
 const shape=JSON.stringify([headings,paragraphs,labels,buttons.map(el=>[el.tagName,el.getAttribute('href')||'',el.getAttribute('type')||'',el.getAttribute('aria-label')||'',el.disabled||false,el.getAttribute('aria-disabled')||''])]);
 if(capture)window.__jobifaiLinkedInReminder={state,root,primary,buttons,shape};
 const old=window.__jobifaiLinkedInReminder;
 if(!old||old.state!==state||old.root!==root||old.primary!==primary||old.shape!==shape||old.buttons.length!==buttons.length||buttons.some((el,i)=>el!==old.buttons[i]))return false;
 return target?primary:true;
}`
