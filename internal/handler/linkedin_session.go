package handler

import (
	"context"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/user/jobifai/internal/browser"
)

type sessionLoader interface {
	Load(userID, platform string) ([]browser.Cookie, error)
}

// Only accept the signed-in member's own profile. Never visit a supplied
// third-party URL with account cookies. The caller canonicalizes link.
func (h *SettingsHandlers) connectedMember(ctx context.Context, userID, link string) (memberImport, error) {
	loader, ok := h.svc.SessionStore.(sessionLoader)
	if !ok {
		return memberImport{}, nil
	}
	unlock := h.svc.lockBrowserWork(userID)
	defer unlock()
	cookies, err := loader.Load(userID, "linkedin")
	if err != nil {
		return memberImport{}, nil
	}
	var scoped []browser.Cookie
	for _, c := range cookies {
		host := strings.TrimPrefix(c.Domain, ".")
		if host == "linkedin.com" || host == "www.linkedin.com" {
			scoped = append(scoped, c)
		}
	}
	if len(scoped) == 0 || ctx.Err() != nil {
		return memberImport{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	l := browser.NewLauncher().Context(ctx).Headless(true)
	control, err := l.Launch()
	if err != nil {
		return memberImport{}, nil
	}
	defer l.Cleanup()
	defer l.Kill()
	b := rod.New().ControlURL(control).Context(ctx)
	if b.Connect() != nil {
		return memberImport{}, nil
	}
	defer func() { _ = b.Close() }()
	page, err := b.Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil || page.SetCookies(browser.ToCookieParams(scoped)) != nil || page.Navigate("https://www.linkedin.com/in/me/") != nil {
		return memberImport{}, nil
	}
	if page.Wait(rod.Eval(`() => {
 const path=location.pathname
 if (/^\/(authwall|login|checkpoint|uas)\b/.test(path)) return true
 return path.startsWith('/in/') && !/^\/in\/me\/?$/.test(path) &&
   !!document.querySelector('main a[href*="/edit/intro"], [role="main"] a[href*="/edit/intro"]')
}`)) != nil {
		return memberImport{}, nil
	}
	info, err := page.Info()
	if err != nil || memberURL(info.URL) != link {
		return memberImport{}, nil
	}
	return readMemberSections(page, link)
}

// LinkedIn lazy-loads sections in a nested scroll container. Read only
// professional sections, excluding private widgets, activity and sidebars.
const memberScript = `async link => {` + expandDescriptions + `
 const root=document.querySelector('main, [role="main"]')
 if (!root) return []
 const matches=()=>location.origin+location.pathname.replace(/\/?$/,'/')===link
 const intro=root.querySelector('a[href*="/edit/intro"]')?.closest('section')
 if (!intro || !matches()) return []
 // Scroll through the profile instead of jumping over lazy sections.
 let scroll=root
 while(scroll && !(scroll.scrollHeight>scroll.clientHeight && /auto|scroll/.test(getComputedStyle(scroll).overflowY))) scroll=scroll.parentElement
 scroll=scroll||document.scrollingElement
 for(let i=0;i<16;i++){
   scroll.scrollBy(0,Math.max(350,scroll.clientHeight*0.85))
   await new Promise(resolve=>setTimeout(resolve,400))
   if (Array.from(root.querySelectorAll('h2')).some(h=>/^(Following|Interests|Languages|Interessen|Sprachen)\b/i.test(h.innerText)) && i>=6) break
 }
 if(!matches()) return []
 const allowed=/^(About|Experience|Education|Licenses & certifications|Skills|Languages|Projects|Volunteer experience|Publications|Honors & awards|Über mich|Berufserfahrung|Ausbildung|Kenntnisse|Projekte|Sprachen)(?:\s*\([\d,]+\))?$/i
 const parts=[{Text:intro.innerText.split(/\n(?:Open to|Add profile section|Contact info|Offen für|Kontaktinfo)/i)[0]}]
 for(const h of root.querySelectorAll('h2')){
   if(!allowed.test(h.innerText.trim())) continue
   const section=h.closest('section')
   if(!section || section.closest('aside') || section.contains(intro)) continue
   await expand(section)
   const count=Number(h.innerText.match(/\(([\d,]+)\)/)?.[1].replaceAll(',','')||0)
   const more=[...section.querySelectorAll('a[href]')].find(a=>a.href.startsWith(link+'details/') &&
     /^(show all|alle anzeigen|alle .* anzeigen)/i.test(a.innerText.trim()))
   const kind=more?.href.slice((link+'details/').length).match(/^([a-z-]+)\/?$/)?.[1]||''
   parts.push({Text:section.innerText,Kind:kind,Count:count})
 }
 return matches()?parts:[]
}`
