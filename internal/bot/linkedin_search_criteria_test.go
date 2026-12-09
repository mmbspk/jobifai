package bot

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func linkedInNativeCriteriaFixture(mode string) string {
	body := searchFixtureHTML("linkedin", "123", "Engineer", "Employer", "article")
	controls := `<div componentkey="JobsSearchFilters" style="display:none"><button onclick="window.wrongClick=true">Employment type</button></div>
 <div componentkey="JobsSearchFilters"><button aria-expanded="false" aria-controls="native-filter">Experience level</button><button aria-expanded="false" aria-controls="native-filter">Employment type</button><button aria-expanded="false" aria-controls="native-filter">Workplace type</button></div>
 <div componentkey="searchResultsHeaderComponent"><button aria-label="Location Australia" aria-expanded="false" aria-controls="native-location">Australia</button></div>`
	script := `<script>
 window.opens=[];window.changes=[];window.savedLocation='Australia';
 const mode=MODE;
 if(mode==='unsaved-value')window.savedLocation='Adelaide, South Australia, Australia';
 const sets={'Employment type':['f_JT',{'F':'Full-time','P':'Part-time','C':'Contract','T':'Temporary','I':'Internship','V':'Volunteer','O':'Other'}],'Experience level':['f_E',{'1':'Internship','2':'Entry level','3':'Associate','4':'Mid-Senior level','5':'Director','6':'Executive'}],'Workplace type':['f_WT',{'1':'On-site','2':'Remote','3':'Hybrid'}]};
 document.querySelectorAll('[componentkey=JobsSearchFilters] button').forEach(opener=>{if(opener.closest('[style]'))return;opener.onclick=()=>{
 window.opens.push(opener.textContent);const [key,options]=sets[opener.textContent],popup=document.createElement('div');popup.id='native-filter';popup.setAttribute('role','dialog');opener.setAttribute('aria-expanded','true');
 for(const [code,name] of Object.entries(options)){const input=document.createElement('input');input.type='checkbox';input.id='native-'+code;input.value=code;input.checked=(new URL(location.href).searchParams.get(key)||'').split(',').includes(code);const label=document.createElement('label');label.htmlFor=input.id;label.textContent=name;popup.append(input,label);input.onchange=()=>{window.changes.push(key+':'+code);if(mode==='ignore-url')return;const u=new URL(location.href);const selected=[...popup.querySelectorAll('input:checked')].map(x=>x.value);if(selected.length)u.searchParams.set(key,selected.join(','));else u.searchParams.delete(key);history.replaceState({},'',u);};}
 if(mode==='unknown-selected'){const x=document.createElement('input');x.type='checkbox';x.id='unknown';x.checked=true;const label=document.createElement('label');label.htmlFor=x.id;label.textContent='Unsupported category';popup.append(x,label);}
 const done=document.createElement('button');done.textContent='Show results';done.onclick=()=>{popup.remove();opener.setAttribute('aria-expanded','false');};popup.append(done);document.body.append(popup);
 };});
 if(mode==='replace-opener-hover'){const button=[...document.querySelectorAll('[componentkey=JobsSearchFilters] button')].find(el=>!el.closest('[style]')&&el.textContent==='Experience level');button.onmouseenter=()=>{button.textContent='Reset';};}
 const opener=document.querySelector('[componentkey=searchResultsHeaderComponent] button');opener.onclick=()=>{
 window.opens.push('Location');opener.setAttribute('aria-expanded','true');const popup=document.createElement('div');popup.id='native-location';popup.setAttribute('role','dialog');const input=document.createElement('input');input.setAttribute('aria-label','Location');input.value=window.savedLocation;popup.append(input);
 input.oninput=()=>{popup.querySelectorAll('[role=option]').forEach(x=>x.remove());const option=document.createElement('div');option.setAttribute('role','option');option.textContent=mode==='wrong-location'?'Adelaide, California, United States':input.value;option.onclick=()=>{window.savedLocation=mode==='not-persisted'?'Australia':option.textContent;opener.textContent='Adelaide';opener.setAttribute('aria-label','Location Adelaide');const u=new URL(location.href);u.searchParams.delete('location');u.searchParams.set('geoId','104123456');history.replaceState({},'',u);popup.remove();opener.setAttribute('aria-expanded','false');};popup.append(option);};
 const done=document.createElement('button');done.textContent='Done';done.onclick=()=>{popup.remove();opener.setAttribute('aria-expanded','false');};popup.append(done);document.body.append(popup);
 };
 </script>`
	script = strings.Replace(script, "MODE", fmt.Sprintf("%q", mode), 1)
	switch mode {
	case "delayed-url":
		script = strings.Replace(script, "history.replaceState({},'',u);};}", "setTimeout(()=>history.replaceState({},'',u),350);};}", 1)
	case "delayed-state":
		script = strings.Replace(script, "input.onchange=()=>{window.changes", "input.onchange=()=>{const accepted=input.checked;input.checked=!accepted;setTimeout(()=>{input.checked=accepted;window.changes", 1)
		script = strings.Replace(script, "history.replaceState({},'',u);};}", "history.replaceState({},'',u);},350);};}", 1)
	case "ignored-state":
		script = strings.Replace(script, "input.onchange=()=>{window.changes", "input.onchange=()=>{input.checked=!input.checked;window.changes", 1)
	case "delayed-location-url":
		script = strings.Replace(script, "history.replaceState({},'',u);popup.remove();", "setTimeout(()=>history.replaceState({},'',u),700);popup.remove();", 1)
	case "unchanged-location-url":
		script = strings.Replace(script, "history.replaceState({},'',u);popup.remove();", "popup.remove();", 1)
	case "delayed-close":
		script = strings.ReplaceAll(script, "done.onclick=()=>{popup.remove();opener.setAttribute('aria-expanded','false');};", "done.onclick=()=>{setTimeout(()=>{popup.remove();opener.setAttribute('aria-expanded','false');},350);};")
	}
	return strings.Replace(body, "</body>", controls+script+"</body>", 1)
}

func linkedInCriteriaRequest() searchRecoveryRequest {
	return searchRecoveryRequest{Platform: "linkedin", ExpectedURL: "https://www.linkedin.com/jobs/search/?keywords=Engineer&location=Adelaide%2C+South+Australia%2C+Australia&f_JT=F%2CC&f_E=4%2C5&f_TPR=r604800", Keyword: "Engineer", Location: "Adelaide, South Australia, Australia"}
}

const linkedInDroppedCriteriaURL = "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&f_TPR=r604800"

func linkedInNativeRichCriteriaFixture(mode string) string {
	html := linkedInNativeCriteriaFixture(mode)
	html = strings.ReplaceAll(html, ` aria-controls="native-filter"`, "")
	html = strings.ReplaceAll(html, ` aria-controls="native-location"`, "")
	html = strings.ReplaceAll(html, `popup.setAttribute('role','dialog')`, `popup.setAttribute('popover','manual')`)
	html = strings.Replace(html, `const input=document.createElement('input');input.setAttribute('aria-label','Location');input.value=window.savedLocation;popup.append(input);`, `const input=document.createElement('div');input.setAttribute('role','textbox');input.setAttribute('contenteditable','true');input.setAttribute('aria-label','Location');input.setAttribute('componentkey','LocationTypeahead_TextEditor');input.textContent=window.savedLocation;const options=document.createElement('div');options.setAttribute('componentkey','semanticSearchBoxLocationList');popup.append(input,options);`, 1)
	html = strings.Replace(html, `popup.querySelectorAll('[role=option]').forEach(x=>x.remove());const option=document.createElement('div');option.setAttribute('role','option');`, `options.querySelectorAll('button').forEach(x=>x.remove());const option=document.createElement('button');option.type='button';`, 1)
	html = strings.Replace(html, `:input.value;option.onclick`, `:input.textContent;option.onclick`, 1)
	html = strings.Replace(html, `popup.append(option);`, `options.append(option);`, 1)
	html = strings.ReplaceAll(html, `document.body.append(popup);`, `document.body.append(popup);popup.showPopover();`)
	if strings.Contains(mode, "link-options") {
		html = strings.Replace(html, `const option=document.createElement('button');option.type='button';`, `const option=document.createElement('a');const destination=new URL(location.href);destination.searchParams.set('geoId','104123456');option.href=destination;`, 1)
		html = strings.Replace(html, `options.append(option);`, `popup.append(option);`, 1)
		html = strings.Replace(html, `option.onclick=()=>{`, `option.onclick=event=>{event.preventDefault();window.locationLinkTrusted=event.isTrusted;`, 1)
		if strings.Contains(mode, "abbreviated-link-options") {
			html = strings.Replace(html, "window.savedLocation=mode==='not-persisted'?'Australia':option.textContent;", "window.savedLocation='Adelaide, SA';", 1)
			html = strings.Replace(html, "opener.setAttribute('aria-label','Location Adelaide');", "opener.setAttribute('aria-label','Location Adelaide, SA (40 km)');", 1)
			html = strings.Replace(html, `popup.append(input,options);`, `popup.append(input,options);if(new URL(location.href).searchParams.get('geoId')){const recent=document.createElement('a');recent.textContent='Adelaide, South Australia, Australia';const u=new URL(location.href);recent.href=u;popup.append(recent);}`, 1)
			if mode == "wrong-abbreviated-link-options" {
				html = strings.Replace(html, "recent.href=u;", "u.searchParams.set('geoId','999');recent.href=u;", 1)
			}
		}
		if mode == "rebind-link-options" {
			html = strings.Replace(html, "const opener=document.querySelector('[componentkey=searchResultsHeaderComponent] button');", "let opener=document.querySelector('[componentkey=searchResultsHeaderComponent] button');", 1)
			html = strings.Replace(html, `history.replaceState({},'',u);popup.remove();`, `history.replaceState({},'',u);const oldOpener=opener;opener=oldOpener.cloneNode(true);opener.onclick=oldOpener.onclick;oldOpener.replaceWith(opener);popup.remove();`, 1)
		}
		if mode == "delayed-rebind-link-options" {
			html = strings.Replace(html, "const opener=document.querySelector('[componentkey=searchResultsHeaderComponent] button');", "let opener=document.querySelector('[componentkey=searchResultsHeaderComponent] button');", 1)
			html = strings.Replace(html, `history.replaceState({},'',u);popup.remove();`, `history.replaceState({},'',u);const oldOpener=opener,parent=oldOpener.parentNode;opener=oldOpener.cloneNode(true);opener.onclick=oldOpener.onclick;oldOpener.remove();setTimeout(()=>parent.append(opener),350);popup.remove();`, 1)
		}
		if mode == "foreign-link-options" {
			html = strings.Replace(html, "option.href=destination;", "option.href='https://outside.example/jobs/search-results/?keywords=Engineer&geoId=123';", 1)
		}
		if mode == "wrong-query-link-options" {
			html = strings.Replace(html, "option.href=destination;", "destination.searchParams.set('keywords','Different role');option.href=destination;", 1)
		}
		if mode == "job-link-options" {
			html = strings.Replace(html, "option.href=destination;", "destination.pathname='/jobs/view/123/';option.href=destination;", 1)
		}
		if mode == "rebound-link-options" {
			html = strings.Replace(html, "option.href=destination;", "option.href=destination;option.onmouseenter=()=>{destination.searchParams.set('geoId','999');option.href=destination;};", 1)
		}
	}
	if mode == "refocus-caret" {
		html = strings.Replace(html, `input.textContent=window.savedLocation;`, `input.textContent=window.savedLocation;input.focus=function(){HTMLElement.prototype.focus.call(this);window.editorFocusCalls=(window.editorFocusCalls||0)+1;const range=document.createRange();range.selectNodeContents(this);range.collapse(false);const selection=getSelection();selection.removeAllRanges();selection.addRange(range);};`, 1)
	}
	if mode == "selection-blocked" {
		html = strings.Replace(html, `input.textContent=window.savedLocation;`, `input.textContent=window.savedLocation;input.onkeydown=event=>{if(event.key.toLowerCase()==='a'&&(event.metaKey||event.ctrlKey))event.preventDefault();};input.addEventListener('input',()=>window.unexpectedInput=true);`, 1)
	}
	if strings.HasPrefix(mode, "native-receipt") {
		html = strings.ReplaceAll(html, "popup.setAttribute('popover','manual');", "popup.setAttribute('popover','manual');popup.tabIndex=-1;")
		html = strings.Replace(html, `opener.onclick=()=>{`, `opener.onclick=(event)=>{if(opener.getAttribute('aria-expanded')==='true'){window.nativeDismissTrusted=event.isTrusted;const current=document.querySelector('[popover]');if(current)current.remove();opener.setAttribute('aria-expanded','false');return;}`, 1)
		html = strings.ReplaceAll(html, `document.body.append(popup);popup.showPopover();`, `document.body.append(popup);popup.showPopover();document.addEventListener('keydown',event=>{if(event.key==='Escape'&&popup.isConnected){popup.remove();opener.setAttribute('aria-expanded','false');}});`)
		html = strings.Replace(html, "'4':'Mid-Senior level'", "'4':'Senior'", 1)
		html = strings.Replace(html, `input.checked=(new URL(location.href).searchParams.get(key)||'').split(',').includes(code);`, `input.checked=(window.nativeSelections?.[key]||(new URL(location.href).searchParams.get(key)||'').split(',')).includes(code);`, 1)
		html = strings.Replace(html, `history.replaceState({},'',u);};}`, `window.nativeSelections=window.nativeSelections||{};window.nativeSelections[key]=selected;};}`, 1)
		html = strings.Replace(html, `const done=document.createElement('button');done.textContent='Show results';done.onclick=()=>{popup.remove();opener.setAttribute('aria-expanded','false');};`, `const done=document.createElement('a');done.textContent='Show results';done.href=location.href;done.onclick=event=>{event.preventDefault();window.nativeCommitTrusted=event.isTrusted;const u=new URL(location.href),selected=window.nativeSelections?.[key]||[];if(key==='f_E'){u.searchParams.delete(key);u.searchParams.set('f_NATIVE_LEVEL','level:'+selected.join(','));}else{if(selected.length)u.searchParams.set(key,selected.join(','));else u.searchParams.delete(key);}history.replaceState({},'',u);popup.remove();opener.setAttribute('aria-expanded','false');};`, 1)
		if mode == "native-receipt-unconfirmed" {
			html = strings.Replace(html, "history.replaceState({},'',u);popup.remove();opener.setAttribute('aria-expanded','false');};", "history.replaceState({},'',u);window.nativeSelections={};popup.remove();opener.setAttribute('aria-expanded','false');};", 1)
		}
		if mode == "native-receipt-stale-expanded" {
			html = strings.Replace(html, "if(current)current.remove();opener.setAttribute('aria-expanded','false');return;", "if(current)current.remove();window.nativeStaleExpanded=true;return;", 1)
		}
		if mode == "native-receipt-delayed-confirmation" || mode == "native-receipt-rebound-confirmation" {
			hydrate := `history.replaceState({},'',u);popup.remove();opener.setAttribute('aria-expanded','false');const saved=window.nativeSelections;window.nativeSelections={...saved,[key]:[]};setTimeout(()=>{window.nativeSelections=saved;document.querySelectorAll('[popover] input').forEach(input=>input.checked=(saved[key]||[]).includes(input.value));},350);`
			if mode == "native-receipt-rebound-confirmation" {
				hydrate += `setTimeout(()=>{const previous=opener;opener=previous.cloneNode(true);opener.onclick=previous.onclick;opener.setAttribute('aria-expanded','false');previous.replaceWith(opener);document.querySelectorAll('[popover]').forEach(p=>p.remove());},100);`
			}
			html = strings.Replace(html, "history.replaceState({},'',u);popup.remove();opener.setAttribute('aria-expanded','false');};", hydrate+"};", 1)
		}
	}
	if mode == "rebound-editor" {
		html = strings.Replace(html, `input.textContent=window.savedLocation;`, `input.textContent=window.savedLocation;input.onfocus=()=>input.setAttribute('contenteditable','false');`, 1)
	}
	return html
}

func TestLinkedInNativeCriteriaSelectedCaptionsRequireOwnedGroupOptions(t *testing.T) {
	for _, mode := range []string{"selected", "badge", "aria-proxy", "proxy-name-mismatch", "proxy-multiple-controls", "shared", "wrong-group"} {
		t.Run(mode, func(t *testing.T) {
			html := linkedInNativeCriteriaFixture("success")
			html = strings.Replace(html, "sets[opener.textContent]", "sets[opener.dataset.filterName||opener.textContent]", 1)
			if strings.HasPrefix(mode, "proxy-") || mode == "aria-proxy" {
				proxy := `const label=document.createElement('span');label.textContent=name;input.setAttribute('aria-label',name);input.style.cssText='position:absolute;width:0;height:0;opacity:0;pointer-events:none';const row=document.createElement('div'),box=document.createElement('div'),inner=document.createElement('div');inner.append(input);box.append(inner);row.append(box,label);row.style.cssText='padding:12px;cursor:pointer';row.onclick=event=>{window.proxyTrusted=event.isTrusted;input.checked=!input.checked;input.dispatchEvent(new Event('change'));};popup.append(row);`
				if mode == "proxy-name-mismatch" {
					proxy = strings.Replace(proxy, "input.setAttribute('aria-label',name)", "input.setAttribute('aria-label','Unrelated option')", 1)
				}
				if mode == "proxy-multiple-controls" {
					proxy = strings.Replace(proxy, "inner.append(input);", "const other=input.cloneNode();other.id='other-'+code;inner.append(input,other);", 1)
				}
				html = strings.Replace(html, `const label=document.createElement('label');label.htmlFor=input.id;label.textContent=name;popup.append(input,label);`, proxy, 1)
			}
			captions := `document.querySelectorAll('[componentkey=JobsSearchFilters]:not([style]) button').forEach(button=>{button.dataset.filterName=button.textContent;const captions={'Experience level':'Senior','Employment type':'Contract','Workplace type':'Remote'};button.textContent=captions[button.textContent];});`
			if mode == "badge" {
				captions = strings.Replace(captions, "'Contract'", "'2Employment type'", 1)
			}
			if mode == "shared" {
				captions = strings.Replace(captions, "'Senior'", "'Internship'", 1)
			}
			if mode == "wrong-group" {
				captions = strings.Replace(captions, "'Experience level':'Senior','Employment type':'Contract'", "'Experience level':'Unknown level','Employment type':'Senior'", 1)
			}
			html = strings.Replace(html, "</script>", captions+"</script>", 1)
			b := New(Config{UserID: "criteria-fixture"})
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
			req := linkedInCriteriaRequest()
			req.ExpectedURL += "&f_WT=1%2C3"
			resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, req)
			if mode == "shared" || mode == "wrong-group" || strings.HasPrefix(mode, "proxy-") {
				require.Error(t, err)
				state, readErr := page.Eval("()=>window.changes.length")
				require.NoError(t, readErr)
				// Workplace recovery completes first. The rejected experience
				// caption must not change either experience or employment.
				wantChanges := 2
				if strings.HasPrefix(mode, "proxy-") {
					wantChanges = 0
				}
				require.Equal(t, wantChanges, state.Value.Int())
				return
			}
			require.NoError(t, err)
			require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
			u, parseErr := url.Parse(currentPageURL(page))
			require.NoError(t, parseErr)
			require.Equal(t, "1,3", u.Query().Get("f_WT"))
			require.Equal(t, "4,5", u.Query().Get("f_E"))
			require.Equal(t, "F,C", u.Query().Get("f_JT"))
			if mode == "aria-proxy" {
				trusted, readErr := page.Eval("()=>window.proxyTrusted===true")
				require.NoError(t, readErr)
				require.True(t, trusted.Value.Bool())
			}
		})
	}
}

func TestLinkedInNativeCriteriaRestoresRichLocationAndUncontrolledPopovers(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeRichCriteriaFixture("success") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	_, err := page.Eval(`()=>{const unrelated=document.createElement('div');unrelated.setAttribute('popover','manual');unrelated.innerHTML='<input aria-label="Location" value="Adelaide, South Australia, Australia"><button onclick="window.wrongClick=true">Adelaide, South Australia, Australia</button>';document.body.append(unrelated);unrelated.showPopover();}`)
	require.NoError(t, err)
	resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, linkedInCriteriaRequest())
	require.NoError(t, err)
	require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
	u, err := url.Parse(resolved.ExpectedURL)
	require.NoError(t, err)
	require.Equal(t, "104123456", u.Query().Get("geoId"))
	require.Equal(t, "F,C", u.Query().Get("f_JT"))
	require.Equal(t, "4,5", u.Query().Get("f_E"))
	state, err := page.Eval(`()=>({wrong:!!window.wrongClick,location:window.savedLocation,opens:window.opens})`)
	require.NoError(t, err)
	require.False(t, state.Value.Get("wrong").Bool())
	require.Equal(t, "Adelaide, South Australia, Australia", state.Value.Get("location").String())
}

func TestLinkedInNativeRichCriteriaRejectsWrongUnpersistedAndReboundLocations(t *testing.T) {
	for _, mode := range []string{"wrong-location", "not-persisted", "rebound-editor"} {
		t.Run(mode, func(t *testing.T) {
			b := New(Config{UserID: "criteria-fixture"})
			br := workerFixtureBrowser(t, func(string) string { return linkedInNativeRichCriteriaFixture(mode) })
			page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
			jobs, _, err := b.readSearchBatch(t.Context(), page, linkedInCriteriaRequest(), "Adelaide")
			require.Error(t, err)
			require.Empty(t, jobs)
			if mode == "rebound-editor" {
				require.Equal(t, recovery.Stale, recovery.ErrorCode(err))
			}
		})
	}
}

func TestLinkedInNativeCriteriaRestoresExactSelectionsBeforeReadingCards(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture", RecoveryModel: &searchFixtureModel{}, RecoveryStore: &recovery.MemoryStore{}})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("success") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	req := linkedInCriteriaRequest()
	resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, req)
	if failure, ok := err.(*recovery.Error); ok {
		t.Logf("scope diagnostic: %s", failure.Diagnostic)
	}
	require.NoError(t, err)
	require.Error(t, searchQueryMatches(req, currentPageURL(page)), "the original URL guard remains strict")
	require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
	u, err := url.Parse(resolved.ExpectedURL)
	require.NoError(t, err)
	require.Equal(t, "104123456", u.Query().Get("geoId"))
	require.Empty(t, u.Query().Get("location"))
	require.Equal(t, "F,C", u.Query().Get("f_JT"))
	require.Equal(t, "4,5", u.Query().Get("f_E"))
	jobs, empty, err := b.readSearchBatch(t.Context(), page, resolved, "Adelaide")
	require.NoError(t, err)
	require.False(t, empty)
	require.Len(t, jobs, 1)
	require.Equal(t, "123", jobs[0].ID)
	probe, err := page.Eval(`()=>JSON.stringify({wrong:!!window.wrongClick,opens:window.opens,changes:window.changes,location:window.savedLocation})`)
	require.NoError(t, err)
	require.NotContains(t, probe.Value.String(), `"wrong":true`)
	require.Contains(t, probe.Value.String(), "Adelaide, South Australia, Australia")
	before := probe.Value.String()
	_, err = b.restoreLinkedInSearchCriteria(t.Context(), page, resolved)
	require.NoError(t, err)
	probe, err = page.Eval(`()=>JSON.stringify({wrong:!!window.wrongClick,opens:window.opens,changes:window.changes,location:window.savedLocation})`)
	require.NoError(t, err)
	require.Equal(t, before, probe.Value.String(), "a verified native request does not reopen filters while reading/paging")
}

func TestLinkedInNativeCriteriaRejectsUnverifiedSelections(t *testing.T) {
	for _, mode := range []string{"wrong-location", "not-persisted", "ignore-url", "unknown-selected"} {
		t.Run(mode, func(t *testing.T) {
			b := New(Config{UserID: "criteria-fixture"})
			br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture(mode) })
			page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
			jobs, _, err := b.readSearchBatch(t.Context(), page, linkedInCriteriaRequest(), "Adelaide")
			require.Error(t, err)
			require.Equal(t, recovery.InvalidScope, recovery.ErrorCode(err))
			require.Empty(t, jobs)
		})
	}
}

func TestLinkedInNativeCriteriaNeverRepairsContradictoryOrForeignScope(t *testing.T) {
	req := linkedInCriteriaRequest()
	for _, current := range []string{
		strings.Replace(linkedInDroppedCriteriaURL, "Engineer", "Accountant", 1),
		linkedInDroppedCriteriaURL + "&location=Sydney",
		strings.Replace(linkedInDroppedCriteriaURL, "r604800", "r86400", 1),
		linkedInDroppedCriteriaURL + "&f_E=2",
		strings.Replace(linkedInDroppedCriteriaURL, "www.linkedin.com", "foreign.example", 1),
		strings.Replace(linkedInDroppedCriteriaURL, "/jobs/search-results/", "/jobs/view/123/", 1),
		linkedInDroppedCriteriaURL + "&unsupported=anything",
	} {
		require.False(t, linkedInCriteriaRestorable(req, current), current)
	}
	require.True(t, linkedInCriteriaRestorable(req, linkedInDroppedCriteriaURL))
	require.True(t, linkedInCriteriaRestorable(req, linkedInDroppedCriteriaURL+"&geoId=104123456"))
}

func TestLinkedInNativeCriteriaStopsBeforeControlsWhenCancelled(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("success") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := b.restoreLinkedInSearchCriteria(ctx, page, linkedInCriteriaRequest())
	require.ErrorIs(t, err, context.Canceled)
	probe, err := page.Eval(`()=>window.opens.length`)
	require.NoError(t, err)
	require.EqualValues(t, 0, probe.Value.Int())
}

func TestLinkedInNativeCriteriaRejectsReboundControlBeforePress(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("replace-opener-hover") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	req := linkedInCriteriaRequest()
	u, err := url.Parse(req.ExpectedURL)
	require.NoError(t, err)
	q := u.Query()
	q.Del("location")
	u.RawQuery = q.Encode()
	req.ExpectedURL, req.Location = u.String(), ""
	jobs, _, err := b.readSearchBatch(t.Context(), page, req, "")
	require.Error(t, err)
	require.Equal(t, recovery.Stale, recovery.ErrorCode(err))
	require.Empty(t, jobs)
	probe, err := page.Eval(`()=>window.opens.length`)
	require.NoError(t, err)
	require.EqualValues(t, 0, probe.Value.Int())
}

func TestLinkedInNativeCriteriaStaleLookupDoesNotWaitForDeadline(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("success") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	r := linkedInCriteriaRecovery{b: b, page: page, request: linkedInCriteriaRequest()}
	frame, err := r.capture(t.Context(), "opener", "Experience level", nil)
	require.NoError(t, err)
	require.Len(t, frame.Nodes, 1)
	_, err = page.Eval(`()=>{const el=[...document.querySelectorAll('[componentkey=JobsSearchFilters]:not([style]) button')].find(el=>el.textContent==='Experience level');el.replaceWith(el.cloneNode(true));}`)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	err = r.click(ctx, frame, frame.Nodes[0])
	require.Equal(t, recovery.Stale, recovery.ErrorCode(err))
	require.NoError(t, ctx.Err(), "a detached ref cannot return and must fail before exhausting the search deadline")
	probe, readErr := page.Eval("()=>window.opens.length")
	require.NoError(t, readErr)
	require.Zero(t, probe.Value.Int())
}

func TestLinkedInNativeCriteriaVisibleControlDoesNotWaitForRAFStability(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("success") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	r := linkedInCriteriaRecovery{b: b, page: page, request: linkedInCriteriaRequest()}
	frame, err := r.capture(t.Context(), "opener", "Experience level", nil)
	require.NoError(t, err)
	require.Len(t, frame.Nodes, 1)
	_, err = page.Eval(`()=>{const el=[...document.querySelectorAll('[componentkey=JobsSearchFilters]:not([style]) button')].find(el=>el.textContent==='Experience level');const rect=el.getBoundingClientRect.bind(el);let reads=0;el.getBoundingClientRect=()=>{const r=rect();return new DOMRect(r.x+(reads++%2),r.y,r.width,r.height);};}`)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	require.NoError(t, r.click(ctx, frame, frame.Nodes[0]))
	probe, readErr := page.Eval("()=>window.opens.length")
	require.NoError(t, readErr)
	require.EqualValues(t, 1, probe.Value.Int())
}

func TestLinkedInNativeCriteriaRespectsSharedActionBudget(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("success") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	_, err := b.restoreLinkedInSearchCriteria(recovery.WithBudget(t.Context(), 0, 0), page, linkedInCriteriaRequest())
	require.Error(t, err)
	require.Equal(t, recovery.BudgetExceeded, recovery.ErrorCode(err))
	probe, err := page.Eval(`()=>window.opens.length`)
	require.NoError(t, err)
	require.EqualValues(t, 0, probe.Value.Int())
}

func TestLinkedInNativeCriteriaDoesNotTrustAnUncommittedLocationTextValue(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("unsaved-value") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL+"&geoId=999999999")
	resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, linkedInCriteriaRequest())
	require.NoError(t, err)
	u, err := url.Parse(resolved.ExpectedURL)
	require.NoError(t, err)
	require.Equal(t, "104123456", u.Query().Get("geoId"), "the native suggestion must establish the geography rather than reuse an unrelated geoId")
}

func TestLinkedInNativeCriteriaCanonicalizesVerifiedFilterSetsWithoutMutatingCaller(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("success") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	req := linkedInCriteriaRequest()
	req.ExpectedURL = strings.Replace(req.ExpectedURL, "f_JT=F%2CC", "f_JT=C%2CF", 1)
	req.ExpectedURL = strings.Replace(req.ExpectedURL, "f_E=4%2C5", "f_E=5%2C4", 1)
	req.Filters = map[string]string{"f_JT": "C,F", "f_E": "5,4", "f_TPR": "r604800"}
	resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, req)
	require.NoError(t, err)
	require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
	require.Equal(t, "F,C", resolved.Filters["f_JT"])
	require.Equal(t, "4,5", resolved.Filters["f_E"])
	require.Equal(t, "C,F", req.Filters["f_JT"])
	require.Equal(t, "5,4", req.Filters["f_E"])
	require.Error(t, searchQueryMatches(req, currentPageURL(page)), "the general caller guard is unchanged")
}

func TestLinkedInNativeCriteriaWaitsForAcceptedStateAndCommittedURLWithoutReplay(t *testing.T) {
	for _, mode := range []string{"delayed-state", "delayed-url", "delayed-close"} {
		t.Run(mode, func(t *testing.T) {
			b := New(Config{UserID: "criteria-fixture"})
			br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture(mode) })
			page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
			resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, linkedInCriteriaRequest())
			require.NoError(t, err)
			require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
			probe, err := page.Eval(`()=>JSON.stringify(window.changes)`)
			require.NoError(t, err)
			require.JSONEq(t, `["f_E:4","f_E:5","f_JT:F","f_JT:C"]`, probe.Value.String(), "one press per requested option, including delayed accepted state")
			closed, err := page.Eval(jsLinkedInCriteriaClosed)
			require.NoError(t, err)
			require.True(t, closed.Value.Bool())
		})
	}
}

func TestLinkedInNativeCriteriaDoesNotReplayAnUnacceptedSelection(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("ignored-state") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	req := linkedInCriteriaRequest()
	u, err := url.Parse(req.ExpectedURL)
	require.NoError(t, err)
	q := u.Query()
	q.Del("location")
	u.RawQuery = q.Encode()
	req.ExpectedURL, req.Location = u.String(), ""
	_, err = b.restoreLinkedInSearchCriteria(t.Context(), page, req)
	require.Equal(t, recovery.InvalidScope, recovery.ErrorCode(err))
	probe, err := page.Eval(`()=>JSON.stringify(window.changes)`)
	require.NoError(t, err)
	require.JSONEq(t, `["f_E:4"]`, probe.Value.String())
}

func TestLinkedInNativeCriteriaRejectsInvalidCallerScopeBeforeActions(t *testing.T) {
	for _, mode := range []string{"origin", "scheme", "path", "keyword", "location", "filters", "missing-location"} {
		t.Run(mode, func(t *testing.T) {
			b := New(Config{UserID: "criteria-fixture"})
			br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("success") })
			page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
			req := linkedInCriteriaRequest()
			switch mode {
			case "origin":
				req.ExpectedURL = strings.Replace(req.ExpectedURL, "www.linkedin.com", "foreign.example", 1)
			case "scheme":
				req.ExpectedURL = strings.Replace(req.ExpectedURL, "https://", "http://", 1)
			case "path":
				req.ExpectedURL = strings.Replace(req.ExpectedURL, "/jobs/search/", "/jobs/view/123/", 1)
			case "keyword":
				req.Keyword = "Accountant"
			case "location":
				req.Location = "Sydney, New South Wales, Australia"
			case "filters":
				req.Filters = map[string]string{"f_E": "2"}
			case "missing-location":
				u, err := url.Parse(req.ExpectedURL)
				require.NoError(t, err)
				q := u.Query()
				q.Del("location")
				u.RawQuery = q.Encode()
				req.ExpectedURL = u.String()
			}
			_, err := b.restoreLinkedInSearchCriteria(t.Context(), page, req)
			require.Equal(t, recovery.InvalidScope, recovery.ErrorCode(err))
			probe, err := page.Eval(`()=>window.opens.length+window.changes.length`)
			require.NoError(t, err)
			require.Zero(t, probe.Value.Int(), "invalid caller authority cannot dispatch native actions")
		})
	}
}

func TestLinkedInNativeCriteriaWaitsForLocationCommitInsteadOfAdoptingOldGeoID(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("delayed-location-url") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL+"&geoId=999999999")
	resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, linkedInCriteriaRequest())
	require.NoError(t, err)
	u, err := url.Parse(resolved.ExpectedURL)
	require.NoError(t, err)
	require.Equal(t, "104123456", u.Query().Get("geoId"))
	require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
}

func TestLinkedInNativeCriteriaDoesNotAdoptAnUnchangedOpaqueGeoID(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeCriteriaFixture("unchanged-location-url") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL+"&geoId=999999999")
	_, err := b.restoreLinkedInSearchCriteria(t.Context(), page, linkedInCriteriaRequest())
	require.Equal(t, recovery.InvalidScope, recovery.ErrorCode(err))
	probe, err := page.Eval(`()=>window.changes.length`)
	require.NoError(t, err)
	require.Zero(t, probe.Value.Int(), "unverified geography cannot reach filter selection or cards")
}

func TestLinkedInNativeRichLocationReplacesWithoutRefocusing(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeRichCriteriaFixture("refocus-caret") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, linkedInCriteriaRequest())
	require.NoError(t, err)
	require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
	state, err := page.Eval("()=>({value:window.savedLocation,focuses:window.editorFocusCalls})")
	require.NoError(t, err)
	require.Equal(t, "Adelaide, South Australia, Australia", state.Value.Get("value").String())
	require.Equal(t, 1, state.Value.Get("focuses").Int(), "native insertion must not refocus and collapse the verified selection")
}

func TestLinkedInNativeRichLocationCannotAppendWhenSelectionIsBlocked(t *testing.T) {
	b := New(Config{UserID: "criteria-fixture"})
	br := workerFixtureBrowser(t, func(string) string { return linkedInNativeRichCriteriaFixture("selection-blocked") })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	jobs, _, err := b.readSearchBatch(t.Context(), page, linkedInCriteriaRequest(), "Adelaide")
	require.Error(t, err)
	require.Empty(t, jobs)
	state, readErr := page.Eval("()=>({value:document.querySelector('[componentkey=LocationTypeahead_TextEditor]')?.textContent,typed:!!window.unexpectedInput})")
	require.NoError(t, readErr)
	require.Equal(t, "Australia", state.Value.Get("value").String())
	require.False(t, state.Value.Get("typed").Bool())
}

func TestLinkedInNativeLocationLinksRequireCurrentQueryAndFreshDestination(t *testing.T) {
	for _, mode := range []string{"native-link-options", "rebind-link-options", "delayed-rebind-link-options", "foreign-link-options", "wrong-query-link-options", "job-link-options", "rebound-link-options"} {
		t.Run(mode, func(t *testing.T) {
			b := New(Config{UserID: "criteria-fixture"})
			br := workerFixtureBrowser(t, func(string) string { return linkedInNativeRichCriteriaFixture(mode) })
			page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
			resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, linkedInCriteriaRequest())
			if mode == "native-link-options" || mode == "rebind-link-options" || mode == "delayed-rebind-link-options" {
				require.NoError(t, err)
				require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
				state, readErr := page.Eval("()=>({trusted:!!window.locationLinkTrusted,value:window.savedLocation})")
				require.NoError(t, readErr)
				require.True(t, state.Value.Get("trusted").Bool())
				require.Equal(t, "Adelaide, South Australia, Australia", state.Value.Get("value").String())
			} else {
				require.Error(t, err)
				state, readErr := page.Eval("()=>!!window.locationLinkTrusted")
				require.NoError(t, readErr)
				require.False(t, state.Value.Bool(), "a foreign, unrelated or rebound destination cannot receive a native press")
			}
		})
	}
}

func TestLinkedInNativeAbbreviatedLocationNeedsMatchingCanonicalHistory(t *testing.T) {
	for _, mode := range []string{"abbreviated-link-options", "wrong-abbreviated-link-options"} {
		t.Run(mode, func(t *testing.T) {
			b := New(Config{UserID: "criteria-fixture"})
			br := workerFixtureBrowser(t, func(string) string { return linkedInNativeRichCriteriaFixture(mode) })
			page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
			resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, linkedInCriteriaRequest())
			if mode == "abbreviated-link-options" {
				require.NoError(t, err)
				require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
				state, readErr := page.Eval("()=>window.savedLocation")
				require.NoError(t, readErr)
				require.Equal(t, "Adelaide, SA", state.Value.String())
			} else {
				require.Error(t, err, "an unrelated history geoId cannot explain an abbreviated editor value")
			}
		})
	}
}

func TestLinkedInNativeFilterEncodingNeedsFreshSelectionConfirmation(t *testing.T) {
	for _, mode := range []string{"native-receipt-success", "native-receipt-stale-expanded", "native-receipt-delayed-confirmation", "native-receipt-rebound-confirmation", "native-receipt-unconfirmed"} {
		t.Run(mode, func(t *testing.T) {
			b := New(Config{UserID: "criteria-fixture"})
			br := workerFixtureBrowser(t, func(string) string { return linkedInNativeRichCriteriaFixture(mode) })
			page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
			req := linkedInCriteriaRequest()
			req.Filters = map[string]string{"f_E": "4,5", "f_JT": "F,C"}
			resolved, err := b.restoreLinkedInSearchCriteria(t.Context(), page, req)
			if mode != "native-receipt-unconfirmed" {
				require.NoError(t, err)
				require.NoError(t, searchQueryMatches(resolved, currentPageURL(page)))
				target, parseErr := url.Parse(resolved.ExpectedURL)
				require.NoError(t, parseErr)
				require.Equal(t, "level:4,5", target.Query().Get("f_NATIVE_LEVEL"))
				require.False(t, target.Query().Has("f_E"))
				require.Equal(t, "4,5", req.Filters["f_E"])
				require.Equal(t, "level:4,5", resolved.Filters["f_NATIVE_LEVEL"])
				require.NotNil(t, resolved.criteriaCommit, "a trusted native commit retains its observed destination for read-only settlement")
				require.Equal(t, string(page.TargetID), resolved.criteriaCommit.targetID)
				require.Equal(t, resolved.ExpectedURL, resolved.criteriaCommit.expectedURL)
				require.False(t, resolved.criteriaCommit.settled)
				trusted, readErr := page.Eval("()=>!!window.nativeCommitTrusted&&!!window.nativeDismissTrusted")
				require.NoError(t, readErr)
				require.True(t, trusted.Value.Bool())
				changes, changesErr := page.Eval("()=>window.changes.length")
				require.NoError(t, changesErr)
				require.EqualValues(t, 4, changes.Value.Int(), "persisted selection hydration must not replay checkbox toggles")
				if mode == "native-receipt-stale-expanded" {
					stale, staleErr := page.Eval("()=>!!window.nativeStaleExpanded")
					require.NoError(t, staleErr)
					require.True(t, stale.Value.Bool(), "a physically dismissed owned popup is closed even when LinkedIn leaves aria-expanded stale")
				}
			} else {
				require.Error(t, err, "a changed encoded URL cannot substitute for a fresh verified selected set")
			}
		})
	}
}
