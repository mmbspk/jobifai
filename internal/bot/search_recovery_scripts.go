package bot

// Capture only the current search surface. The epoch map stays in this browser
// and is never sent to the model or stored as a reusable procedure.
const jsSearchRecoveryHelpers = `
 const parentOf=el=>el.parentElement||(el.getRootNode&&el.getRootNode().host)||null;
 const norm=value=>(value||'').replace(/\s+/g,' ').trim();
 const cardOwner=el=>{
  for(let node=parentOf(el);node&&node!==document.body;node=parentOf(node)){
   if(node.matches('article,li,[role="article"],[role="listitem"],[data-job-id],[componentkey^="job-card-component-ref-"]'))return true;
   if(['DIV','SECTION'].includes(node.tagName)&&!node.matches('main,[role="main"]')){
    const links=[...node.querySelectorAll('a[href]')].filter(a=>{try{return /^\/(?:jobs\/view|job)\/\d+(?:\/|$)/.test(new URL(a.getAttribute('href'),location.href).pathname)}catch{return false}});
    if(links.length&&new Set(links.map(a=>new URL(a.getAttribute('href'),location.href).pathname)).size===1)return true;
   }
  }
  return false;
 };
 const blocked=el=>{
  for(let node=el;node;node=parentOf(node)){
   if(node.matches&&node.matches('aside,script,style,template,[role="dialog"],form,[class*="similar-job"],[class*="jobs-similar"],[class*="people-also-viewed"],[class*="job-details"],[class*="jobs-details"],[data-testid*="recommend"],[data-sdui-screen*="JobDetails"]'))return true;
   if(node.matches&&node.matches('header,footer')&&!cardOwner(node)&&!(node.tagName==='HEADER'&&el.closest('[componentkey="searchResultsHeaderComponent"]')))return true;
   const label=norm(node.getAttribute&&node.getAttribute('aria-label')).toLowerCase();
   if(/^(job details|job description|recommended jobs|similar jobs|people also viewed)$/.test(label))return true;
  }
  return false;
 };
 const nativeDisplayCard=el=>{
  const card=el.closest('[data-job-id],[componentkey^="job-card-component-ref-"]');
  return !!card&&!!nativeHref(card,'linkedin')&&!el.closest('a,button,input,textarea,select');
 };
 const nativeDecorativeSpan=el=>el.tagName==='SPAN'&&!!el.closest('p')&&nativeDisplayCard(el);
 const styledVisible=el=>{
  if(!el||!el.isConnected)return false;
  for(let node=el;node;node=parentOf(node)){
   const style=getComputedStyle(node);
   if(node.hidden||node.getAttribute('aria-hidden')==='true'&&!nativeDecorativeSpan(node)||style.display==='none'||style.visibility==='hidden'||style.visibility==='collapse'||Number(style.opacity)===0)return false;
  }
  return true;
 };
 const physical=el=>{if(!styledVisible(el))return false;const rect=el.getBoundingClientRect();return rect.width>0&&rect.height>0;};
 const visible=el=>physical(el)&&!blocked(el);
 const family=(host,platform)=>{
  host=host.toLowerCase();
  if(platform==='linkedin'&&['www.linkedin.com','linkedin.com'].includes(host))return 'linkedin';
  if(platform==='seek'&&['au.seek.com','www.seek.com.au','seek.com.au','www.seek.com','seek.com'].includes(host))return 'seek_au';
  if(platform==='seek'&&['nz.seek.com','www.seek.co.nz','seek.co.nz'].includes(host))return 'seek_nz';
  return '';
 };
 const nativeMarker=el=>{
  const dataID=el.getAttribute('data-job-id')||'';
  const componentID=((el.getAttribute('componentkey')||'').match(/^job-card-component-ref-(\d+)$/)||[])[1]||'';
  return {dataID,componentID,id:dataID||componentID,conflict:!!dataID&&!!componentID&&dataID!==componentID};
 };
 const nativeHref=(el,platform)=>{
  if(el.tagName!=='A'||!el.getAttribute('href')){
   // Modern LinkedIn cards are clickable ID-marked wrappers without anchors.
   // Derive a read-only listing destination from the observed marker and host,
   // never from a model-supplied URL or a marker on another platform.
   const marker=nativeMarker(el);
   if(platform!=='linkedin'||location.protocol!=='https:'||location.port||family(location.hostname,platform)!=='linkedin'||!/^\d+$/.test(marker.id)||marker.conflict)return '';
   return location.origin+'/jobs/view/'+marker.id+'/';
  }
  try{const url=new URL(el.getAttribute('href'),location.href);const expected=family(location.hostname,platform);
   const path=platform==='linkedin'?/^\/jobs\/view\/(\d+)(?:\/|$)/:/^\/job\/(\d+)(?:\/|$)/;
   const match=url.pathname.match(path);
   if(!match||!expected||url.protocol!=='https:'||url.username||url.password||url.port||family(url.hostname,platform)!==expected)return '';
   return url.origin+(platform==='linkedin'?'/jobs/view/'+match[1]+'/':'/job/'+match[1]);
  }catch{return '';}
 };
 const safeAttributes=el=>{
  const out={};
  for(const attr of [...el.attributes]){
   if(!/^(role|aria-label|itemprop|data-(testid|automation|test|component|part|field|kind|role))$/.test(attr.name))continue;
   if(attr.value.length<=96&&!/[0-9@]|https?:|token|password|session|csrf/i.test(attr.value))out[attr.name]=norm(attr.value);
  }
  return out;
 };
 const nativeCardPath=(el,platform)=>{
  if(platform!=='linkedin')return '';
  let root=null;
  for(let node=el;node&&node!==document.body;node=parentOf(node)){
   if(node.matches('[data-job-id],[componentkey^="job-card-component-ref-"]'))root=node;
  }
  if(!root||root===el)return '';
  const path=[];
  for(let node=el;node&&node!==root;node=parentOf(node)){
   const parent=parentOf(node);if(!parent||path.length>=32)return '';
   const siblings=[...parent.children,...(parent.shadowRoot?[...parent.shadowRoot.children]:[])].filter(child=>child.tagName===node.tagName);
   const index=siblings.indexOf(node);if(index<0)return '';
   path.unshift(node.tagName.toLowerCase()+':'+index);
  }
  return path.join('/');
 };
 const textFor=el=>{
  const children=[...el.children,...(el.shadowRoot?[...el.shadowRoot.children]:[])];
  const nativeParagraph=el.tagName==='P'&&nativeDisplayCard(el)&&!el.querySelector('a,button,input,textarea,select');
  if(children.length&&!nativeParagraph&&!['A','BUTTON','H1','H2','H3','H4','H5','H6'].includes(el.tagName)&&!['heading','status','alert'].includes(el.getAttribute('role')))return '';
  const walker=document.createTreeWalker(el,NodeFilter.SHOW_TEXT),parts=[],decorative=[];let child;
  while(child=walker.nextNode()){const owner=child.parentElement;if(owner&&visible(owner)&&!owner.closest('input,textarea,select,option,script,style,template,svg')){
   const bucket=nativeParagraph&&owner.closest('span[aria-hidden="true"]')?decorative:parts;bucket.push(child.textContent);
  }}
  // Prefer accessible text when present so a decorative duplicate is not
  // appended. Some current titles exist only in the visible decorative span.
  const text=norm(parts.join(' '));return text||norm(decorative.join(' '));
 };
 const nextName=value=>/^(?:view\s+)?next(?:\s+page)?$|^(?:load|show|view)\s+more(?:\s+(?:jobs|results))?$|^more\s+(?:jobs|results)$|^(?:forward|weiter)$|^advance\s+(?:results|page)$/i.test(norm(value));
 const searchDestination=(raw,platform)=>{
  try{
   const current=new URL(location.href),next=new URL(raw,location.href);
   if(next.protocol!=='https:'||next.username||next.password||next.port||family(next.hostname,platform)!==family(current.hostname,platform)||next.pathname.replace(/\/$/,'')!==current.pathname.replace(/\/$/,''))return null;
   const ignored=new Set(['start','page','pageNumber','currentJobId','origin','refId','trackingId','ref','referrer','refresh']);
   const keys=new Set([...current.searchParams.keys(),...next.searchParams.keys()]);
   for(const key of keys){if(!ignored.has(key)&&JSON.stringify(current.searchParams.getAll(key).sort())!==JSON.stringify(next.searchParams.getAll(key).sort()))return null;}
   const forward=['start','page','pageNumber'].some(key=>{const old=Number(current.searchParams.get(key)||(key==='start'?'0':'1')),value=Number(next.searchParams.get(key));return next.searchParams.has(key)&&Number.isInteger(value)&&value>old;});
   const pageKeys=['page','pageNumber'].filter(key=>next.searchParams.has(key));
   const adjacent=pageKeys.length>0&&pageKeys.every(key=>Number(next.searchParams.get(key))===Number(current.searchParams.get(key)||'1')+1);
   return {forward,adjacent,numbered:pageKeys.length>0};
  }catch{return null;}
 };
 const descriptor=(el,index,refs,platform,documentRoot)=>{
  const tag=el.tagName.toLowerCase(),text=textFor(el),role=el.getAttribute('role')||'';
  let parent=parentOf(el);while(parent&&!refs.has(parent))parent=parentOf(parent);
  const disabled=!!el.disabled||el.getAttribute('aria-disabled')==='true';
  const name=norm(el.getAttribute('aria-label')||el.textContent);
  let canNext=['BUTTON','A'].includes(el.tagName)&&(nextName(name)||platform==='linkedin'&&el.tagName==='BUTTON'&&el.getAttribute('data-testid')==='pagination-controls-next-button-visible')&&!/(apply|submit|login|log in|sign in|save|follow|connect|message|upload)/i.test(name);
  if(el.tagName==='A'){const destination=searchDestination(el.getAttribute('href')||'',platform);canNext=!!destination&&(platform==='seek'?(destination.adjacent||canNext&&!destination.numbered):canNext||destination.forward)&&!/(apply|submit|login|sign in|save|follow|connect|message|upload)/i.test(name);}
  if(el.closest('article,[role="article"],[data-job-id],[componentkey^="job-card-component-ref-"]'))canNext=false;
  const style=getComputedStyle(el),scroller=document.scrollingElement;
  const documentScroll=el===documentRoot&&!!scroller&&scroller.scrollHeight>innerHeight+8&&!/(hidden|clip)/.test(getComputedStyle(scroller).overflowY)&&!/(hidden|clip)/.test(getComputedStyle(document.body).overflowY);
  const canScroll=documentScroll||el.scrollHeight>el.clientHeight+8&&el.clientHeight>0&&/(auto|scroll)/.test(style.overflowY);
  const scrollTarget=documentScroll?scroller:el;
  const id=nativeMarker(el).id;
  const zero=/^(?:no (?:matching )?(?:jobs|vacancies|(?:search )?results)(?: found| available)?(?: for .*)?|0 (?:jobs|results)(?: found)?|we (?:could not|couldn't|did not|didn't) find (?:any )?(?:matching )?(?:jobs|results)(?:.*)?)$/i.test(text);
  const loadingName=/^(?:(?:loading|searching)(?:\s+(?:for\s+)?(?:(?:new|more|matching)\s+)?(?:jobs|results|listings))?|please wait)[.… ]*$/i;
  const loadingStatus=['status','alert','progressbar'].includes(role)&&/^(?:loading|searching|fetching|retrieving|updating)\b/i.test(name);
  const indeterminateProgress=role==='progressbar'&&!cardOwner(el)&&!name&&!el.hasAttribute('aria-valuenow');
  const loading=el.getAttribute('aria-busy')==='true'||loadingName.test(text)||loadingName.test(norm(el.getAttribute('aria-label')))||loadingStatus||indeterminateProgress;
  const end=/^(?:no more (?:jobs|results)|you(?:'|’)ve reached the end(?: of (?:the )?results)?)[.! ]*$/i.test(text)||(canNext&&disabled);
  return {ref:'n'+index,parent_ref:parent?'n'+refs.get(parent):'',tag,role,text:text.slice(0,180),attributes:safeAttributes(el),href:nativeHref(el,platform),job_id:/^\d+$/.test(id)?id:'',card_path:nativeCardPath(el,platform),truncated:text.length>180,can_scroll:canScroll,document_scroll:documentScroll,can_next:canNext,disabled,zero_results:zero,loading,end_results:end,scroll_top:canScroll?scrollTarget.scrollTop:0,scroll_height:canScroll?scrollTarget.scrollHeight:0,client_height:canScroll?(documentScroll?innerHeight:scrollTarget.clientHeight):0};
 };
 const searchAuth=platform=>{
  // SEEK reuses sign-in-register for its authenticated avatar container.
  // A wrapper name is not evidence of a visible authentication action.
  const signInAction=el=>physical(el)&&!el.closest('footer')&&/^(sign in|log in|sign in or register)$/i.test(norm(el.getAttribute('aria-label')||el.textContent));
  const gate=[...document.querySelectorAll('input[type="password"],input[name="session_key"],form.login__form,[data-testid="login-form"]')].some(el=>physical(el)&&!el.closest('footer'))||[...document.querySelectorAll('[data-automation="sign in"],[data-automation="sign-in"],[data-automation="sign-in-register"],header a,header button,[role="banner"] a,[role="banner"] button')].some(signInAction);
  const authSelector=platform==='linkedin'?'#global-nav,.global-nav,[data-test-global-nav],[componentkey="primaryNavLinksComponentRef"]':'[data-automation="profile-menu"],[data-automation="user-menu"],[data-automation="sign out"],[data-automation="sign-out"],[data-automation="account name"],[data-automation="mobile-profile-avatar-wrapper"],[data-automation="account-nav"],[data-automation="signed-in-nav"],[aria-label="My account"],[data-automation="profile-link"],[data-automation="profile"],a[href="/dashboard"],button[aria-label*="Profile"],button[aria-label*="profile"]';
  const authenticated=!gate&&[...document.querySelectorAll(authSelector)].some(physical);
  const application=[...document.querySelectorAll('[role="dialog"][aria-label*="Apply"],form[data-testid*="apply"],form[data-automation*="apply"]')].some(physical);
  return {authenticated,application};
 };
 const captureSearch=(epoch,platform)=>{
  const roots=[...document.querySelectorAll('main,[role="main"]')].filter(visible);
  const selected=roots.length?roots:[document.body],elements=[],seen=new Set();let truncated=false,visited=0,captureDepth=0,truncationReason='';
  const bound=reason=>{truncated=true;if(!truncationReason)truncationReason=reason;};
  const walk=(el,depth)=>{
   if(!el||seen.has(el)||!styledVisible(el)||blocked(el)||['INPUT','TEXTAREA','SELECT','OPTION','SCRIPT','STYLE','TEMPLATE','IMG','SVG','CANVAS','IFRAME'].includes(el.tagName.toUpperCase()))return;
   if(++visited>20000){bound('traversal_nodes');return;}
   if(!physical(el)){
    let owned=false;if(nativeHref(el,platform)&&cardOwner(el)){for(let ancestor=parentOf(el);ancestor&&ancestor!==document.body&&!ancestor.matches('main,[role="main"]');ancestor=parentOf(ancestor)){if(physical(ancestor)){owned=true;break}}}
    if(!owned){for(const child of [...el.children,...(el.shadowRoot?[...el.shadowRoot.children]:[])])walk(child,depth);return;}
   }
   seen.add(el);
   const decoration=child=>['IMG','SVG','CANVAS','SCRIPT','STYLE','TEMPLATE'].includes(child.tagName.toUpperCase())||child.tagName==='SPAN'&&!norm(child.textContent)&&!Object.keys(safeAttributes(child)).length&&!child.querySelector('a,button,input,textarea,select,[role]');
   const neutral=el.tagName==='DIV'&&[...el.children].filter(child=>!decoration(child)).length===1&&!Object.keys(safeAttributes(el)).length&&!el.hasAttribute('data-job-id')&&!el.hasAttribute('componentkey')&&el!==selected[0]&&!(el.scrollHeight>el.clientHeight+8&&/(auto|scroll)/.test(getComputedStyle(el).overflowY));
   const evidence=descriptor(el,0,new Map(),platform,selected[0]);
   const ownsLinks=['DIV','SECTION'].includes(el.tagName)&&[...el.querySelectorAll('a[href]')].some(a=>nativeHref(a,platform)&&!blocked(a));
   const structural=selected.includes(el)||['MAIN','ARTICLE','LI','UL','OL','NAV'].includes(el.tagName)||!!evidence.role||Object.keys(evidence.attributes).length>0||!!evidence.href||!!evidence.job_id||evidence.can_next||evidence.can_scroll||evidence.zero_results||evidence.end_results||evidence.loading||(cardOwner(el)&&!!evidence.text)||ownsLinks;
   const retain=!neutral&&structural;
   if(retain){captureDepth=Math.max(captureDepth,depth);if(depth>32||elements.length>=512){bound(depth>32?'semantic_depth':'semantic_nodes');return;}elements.push(el);}
   for(const child of [...el.children,...(el.shadowRoot?[...el.shadowRoot.children]:[])])walk(child,depth+(retain?1:0));
  };
  for(const root of selected)walk(root,0);
  const refs=new Map(elements.map((el,index)=>[el,index])),nodes=elements.map((el,index)=>descriptor(el,index,refs,platform,selected[0]));
  const identityConflict=platform==='linkedin'&&elements.some(el=>nativeMarker(el).conflict);
  const {authenticated,application}=searchAuth(platform);
  const url=new URL(location.href);for(const key of ['origin','refId','trackingId','ref','referrer','refresh','currentJobId','referralSearchId'])url.searchParams.delete(key);url.hash='';
  const data={url:url.href,nodes,loading:nodes.some(n=>n.loading),truncated,capture_nodes:visited,capture_depth:captureDepth,truncation_reason:truncationReason};
  const sourceKeys=elements.map((el,index)=>nodes[index].can_next?(el.getAttribute('href')||''):'');
  return {epoch,platform,elements,data,authenticated,application,sourceKeys,identityConflict};
 };
 // Native pagination needs an execution-only observation, independent of
 // the model projection's wrapper/node caps. Inventory every owned native ID
 // and retain DOM witnesses; only known native forward controls get refs.
 const captureNativeSearch=(epoch,platform)=>{
  const roots=[...document.querySelectorAll('main,[role="main"]')].filter(visible),selected=roots.length?roots:[document.body];
  const ids=new Map(),sources=[],sourceKeys=[],seen=new Set(),controls=[];let identityConflict=false,truncated=false,visited=0,loading=false,captureDepth=0;
  const onSearchSurface=el=>{
   if(!styledVisible(el)||blocked(el))return false;
   if(physical(el))return true;
   for(let node=parentOf(el);node&&node!==document.body&&!node.matches('main,[role="main"]');node=parentOf(node)){if(physical(node))return true;}
   return false;
  };
  const owned=el=>{if(!styledVisible(el)||blocked(el))return false;if(physical(el))return true;if(!nativeHref(el,platform)||!cardOwner(el))return false;for(let node=parentOf(el);node&&node!==document.body&&!node.matches('main,[role="main"]');node=parentOf(node)){if(physical(node))return true;}return false;};
  const subjectFor=el=>nativeMarker(el).id;
  const inspect=el=>{
   if(seen.has(el))return;seen.add(el);
   // Check before nativeHref rejects the mismatch, but only for a current,
   // visible search-surface witness. Hidden recycled cards and blocked detail
   // or recommendation regions are outside the owned inventory.
   if(platform==='linkedin'&&nativeMarker(el).conflict&&onSearchSurface(el))identityConflict=true;
   if(!owned(el))return;
   const subject=subjectFor(el),href=nativeHref(el,platform);
   if(subject&&/^[0-9]+$/.test(subject)&&!ids.has(subject))ids.set(subject,{el,href:''});
   const state=descriptor(el,0,new Map(),platform,null),busy=state.loading;
   if(busy)loading=true;
   if(href){const parts=new URL(href).pathname.split('/').filter(Boolean),id=parts[parts.length-1];if(!ids.has(id)||!ids.get(id).href)ids.set(id,{el,href});for(let node=el;node&&node!==document.body;node=parentOf(node)){const owner=subjectFor(node);if(owner&&/^[0-9]+$/.test(owner)&&owner!==id)identityConflict=true;}}
   const control=physical(el)&&(platform==='linkedin'?el.tagName==='BUTTON'&&(el.getAttribute('aria-label')==='View next page'||el.getAttribute('data-testid')==='pagination-controls-next-button-visible'):['BUTTON','A'].includes(el.tagName)&&descriptor(el,0,new Map(),platform,null).can_next);
   if(control)controls.push(el);
   if(subject||href||control||busy){sources.push(el);sourceKeys.push([subject,href,control,control?el.getAttribute('href')||'':'',busy]);}
   if(ids.size>256||sources.length>4096||controls.length>16)truncated=true;
  };
  const visit=(root,depth)=>{
   captureDepth=Math.max(captureDepth,depth);if(depth>96){truncated=true;return;}if(root.matches)inspect(root);
   for(const el of root.querySelectorAll('*')){
    if(++visited>20000){truncated=true;return;}
    if(el.matches('a[href],[data-job-id],[componentkey],[aria-busy="true"],[aria-label],[role="status"],[role="progressbar"],span,p,button'))inspect(el);
    if(el.shadowRoot&&styledVisible(el)&&!blocked(el))visit(el.shadowRoot,depth+1);
   }
  };
  for(const root of selected)visit(root,0);
  // Numbered page links and Next may point to the same destination. Prefer
  // the explicit Next witness, but retain every source for freshness checks.
  if(platform==='seek'){
   const named=controls.filter(el=>nextName(el.getAttribute('aria-label')||el.textContent));
   if(named.length&&named.every(el=>!el.disabled&&el.getAttribute('aria-disabled')!=='true')){
    const destinations=named.map(el=>el.tagName==='A'?new URL(el.getAttribute('href'),location.href).href:'');
    const compatible=controls.every(el=>named.includes(el)||el.tagName==='A'&&destinations[0]&&new URL(el.getAttribute('href'),location.href).href===destinations[0]);
    if(compatible&&(named.length===1||destinations[0]&&destinations.every(value=>value===destinations[0])))controls.splice(0,controls.length,named[0]);
   }
  }
  // An exact native total matching the complete current inventory is an end
  // witness when the site omits pagination for a single results page. Only
  // the owned search header supplies LinkedIn totals, never a detail panel.
  const counterSelector=platform==='seek'?'[data-automation="jobCounter"]':'[componentkey="searchResultsHeaderComponent"] p';
  const totalPattern=platform==='seek'?/^([0-9][0-9,]*)\s+jobs?$/i:/^([0-9][0-9,]*)\s+results?$/i;
  const counters=[...document.querySelectorAll(counterSelector)].filter(el=>visible(el)&&selected.some(root=>root===el||root.contains(el))&&(platform==='seek'||/\bresults?$/i.test(norm(el.textContent))));
  const totals=counters.map(el=>norm(el.textContent).match(totalPattern));
  const countEnd=!loading&&!truncated&&!identityConflict&&ids.size>0&&!controls.some(el=>!el.disabled&&el.getAttribute('aria-disabled')!=='true')&&counters.length===1&&totals[0]&&Number(totals[0][1].replace(/,/g,''))===ids.size;
  const elements=[],rows=[];
  for(const root of selected){if(!elements.includes(root)){elements.push(root);rows.push({el:root,kind:'root'});}}
  for(const [id,record] of ids){if(elements.length>=300){truncated=true;break;}elements.push(record.el);rows.push({el:record.el,kind:'id',id,href:record.href});}
  for(const el of controls){elements.push(el);rows.push({el,kind:'control'});}
  if(countEnd){elements.push(counters[0]);rows.push({el:counters[0],kind:'end'});sources.push(counters[0]);sourceKeys.push(['exact_total',norm(counters[0].textContent),ids.size]);}
  const refs=new Map(elements.map((el,index)=>[el,index]));
  const nodes=rows.map((row,index)=>{
   if(row.kind==='control'){
    const node=descriptor(row.el,index,refs,platform,null),href=row.el.getAttribute('href')||'';
    // Native observations never enter the model/cache. Preserve an exact
    // navigation attribute here so pre-dispatch rebind cannot adopt its drift.
    if(href)node.attributes.href=href;
    return node;
   }
   if(row.kind==='end')return {...descriptor(row.el,index,refs,platform,null),end_results:true};
   let parent=parentOf(row.el);while(parent&&!refs.has(parent))parent=parentOf(parent);
   return {ref:'n'+index,parent_ref:parent?'n'+refs.get(parent):'',tag:row.el.tagName.toLowerCase(),role:row.el.getAttribute('role')||'',job_id:row.id||'',href:row.href||''};
  });
  const {authenticated,application}=searchAuth(platform);
  const url=new URL(location.href);for(const key of ['origin','refId','trackingId','ref','referrer','refresh','currentJobId','referralSearchId'])url.searchParams.delete(key);url.hash='';
  const data={url:url.href,nodes,loading,truncated,native_navigation:true,capture_nodes:visited,capture_depth:captureDepth,truncation_reason:truncated?'native_inventory':''};
  return {epoch,platform,elements,data,authenticated,application,native:true,sources,sourceKeys,identityConflict};
 };
 const currentSearch=epoch=>{
  const previous=globalThis.__jobifaiSearchRecoveryV1;
  if(!previous||previous.epoch!==epoch)return null;
  const current=previous.native?captureNativeSearch(epoch,previous.platform):captureSearch(epoch,previous.platform);
  if(current.application||current.identityConflict||!current.authenticated&&previous.authenticated)return null;
  if(JSON.stringify(current.sourceKeys)!==JSON.stringify(previous.sourceKeys))return null;
  if(previous.native&&(current.sources.length!==previous.sources.length||current.sources.some((el,index)=>el!==previous.sources[index])))return null;
  // Geometry is verified at a scroll boundary. Bringing a known Next control
  // into view must not itself invalidate unchanged semantic ownership.
  const semantic=({capture_nodes,capture_depth,truncation_reason,...data})=>({...data,nodes:data.nodes.map(({scroll_top,scroll_height,client_height,...node})=>node)});
  if(JSON.stringify(semantic(current.data))!==JSON.stringify(semantic(previous.data))||current.elements.some((el,index)=>el!==previous.elements[index]))return null;
  return previous;
 };
`

const jsCaptureSearchRecovery = `(epoch,platform)=>{` + jsSearchRecoveryHelpers + `
 const frame=captureSearch(epoch,platform);globalThis.__jobifaiSearchRecoveryV1=frame;
 return JSON.stringify({...frame.data,authenticated:frame.authenticated,application:frame.application,identity_conflict:frame.identityConflict});
}`
const jsCheckSearchRecovery = `epoch=>{` + jsSearchRecoveryHelpers + ` return !!currentSearch(epoch); }`
const jsSearchRecoveryElement = `(epoch,ref)=>{` + jsSearchRecoveryHelpers + `
 const frame=currentSearch(epoch);if(!frame)return null;const match=String(ref).match(/^n(\d+)$/);if(!match)return null;
 const index=Number(match[1]),node=frame.data.nodes[index],element=frame.elements[index];
 return node&&element&&node.can_next&&!node.disabled?element:null;
}`
const jsScrollSearchRecovery = `(epoch,ref,amount)=>{` + jsSearchRecoveryHelpers + `
 const frame=currentSearch(epoch);if(!frame)return false;const match=String(ref).match(/^n(\d+)$/);if(!match||amount<1||amount>1000)return false;
 const index=Number(match[1]),node=frame.data.nodes[index],element=frame.elements[index];if(!node||!element||!node.can_scroll)return false;
 const target=node.document_scroll?document.scrollingElement:element;if(Math.abs(target.scrollTop-node.scroll_top)>1)return false;
 if(node.document_scroll)window.scrollBy({top:amount,behavior:'instant'});else element.scrollBy({top:amount,behavior:'instant'});return true;
}`

const jsSearchRecoveryScrollElement = `(epoch,ref)=>{` + jsSearchRecoveryHelpers + `
 const frame=currentSearch(epoch);if(!frame)return null;const match=String(ref).match(/^n(\d+)$/);if(!match)return null;
 const index=Number(match[1]),node=frame.data.nodes[index],element=frame.elements[index];
 return node&&element&&node.can_scroll?element:null;
}`
const jsVerifySearchRecoveryScroll = `(epoch,ref,before,amount)=>{` + jsSearchRecoveryHelpers + `
 const frame=currentSearch(epoch);if(!frame)return false;const match=String(ref).match(/^n(\d+)$/);if(!match)return false;
 const index=Number(match[1]),node=frame.data.nodes[index];
 if(!node||!node.can_scroll||frame.elements[index]!==this||!visible(this))return false;
 const target=node.document_scroll?document.scrollingElement:this,top=target.scrollTop;
 return Math.abs(top-node.scroll_top)<1&&top>before&&top<=before+amount+1;
}`

const searchRecoveryProposalSchema = `The search plan data has mode ('results','empty','end','next','scroll','wait') and only these optional properties: templates, list_ref, card_ref, title_ref, company_ref, location_ref, link_ref, zero_ref, end_ref, control_ref (all observed node-ref strings), amount (integer). For results choose the actual results container, one representative card and that card's title, employer, native listing link and optional location. Follow parent_ref chains: card_ref MUST be a strict descendant of list_ref; title/company/location refs MUST be strict descendants of that same card_ref, never the card itself or a sibling card/detail pane. link_ref must also belong to that card; it may equal card_ref ONLY when that node carries an observed numeric job_id and the matching native LinkedIn href. Modern clickable LinkedIn cards may expose this ID-derived href without an anchor. A field_not_owned_by_card rejection requires correcting the card/field ancestry, not only changing output formatting. For mixed layouts instead supply templates: an array of up to eight objects containing card_ref,title_ref,company_ref,link_ref and optional location_ref, one representative per observed layout under list_ref. Do not mix templates with top-level card/title/company/link/location refs. Prefer an observed enclosing display paragraph when it contains the complete title and gives consistent ownership across plain and decorated inline variants. card_path is browser-observed tag/sibling structure within a native card, not model-supplied code. Together those observed tag/role/attribute/path relationships must cover every captured native listing, never omit an incomplete or unfamiliar card. Optional control_ref denotes an observed next-page control, never Apply. For empty select zero_ref only when the visible current search explicitly reports no results; missing cards alone are not zero results. End needs an observed end_ref, never merely a missing button. Next/scroll are permitted only when request.context.action is advance; choose an observed navigation/scroll ref. Scroll/wait amount is bounded; wait is allowed only during observed loading or navigation_pending. Do not return selectors, code, literals for jobs, query changes, applicant values or credentials. All other unused properties must be omitted.`

const searchRecoveryVerificationSchema = `Independently verify that the plan describes the current authenticated requested search, preserves its keyword, location and filters, excludes detail/recommendation/hidden regions, and maps titles/employers/native URLs to the same observed cards with complete coverage of the selected results list. Card IDs must agree with trusted native listing URLs. Empty/end/loading states require affirmative observed evidence. Navigation must be an observed search-only forward control; an applicant or login action is never supported. The snapshot itself supplies every fact; previous model approval is not evidence. Reject ambiguous field relationships or a model-invented card/status/query.`

const jsCaptureNativeSearchNavigation = `(epoch,platform)=>{` + jsSearchRecoveryHelpers + `
 const frame=captureNativeSearch(epoch,platform);globalThis.__jobifaiSearchRecoveryV1=frame;
 return JSON.stringify({...frame.data,authenticated:frame.authenticated,application:frame.application,identity_conflict:frame.identityConflict});
}`
