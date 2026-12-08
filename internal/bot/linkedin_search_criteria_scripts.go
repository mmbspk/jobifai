package bot

const jsLinkedInCriteriaLabel = `
 const label=el=>norm(el.getAttribute('aria-label')||((el.labels&&[...el.labels].map(x=>x.textContent).join(' '))||el.textContent))
  .replace(/^Filter by /i,'').replace(/\s*\([0-9,]+\)$/,'')
  .replace(/^[0-9,]+\s*(?=(?:Experience level|Employment type|Workplace type)$)/i,'');
`

const jsLinkedInCriteriaCapture = `(epoch,mode,name,labels)=>{` + jsSearchRecoveryHelpers + `
 const previous=globalThis.__jobifaiLinkedInCriteriaV1||{},auth=searchAuth('linkedin');
 const priorRoot=previous.root&&previous.root.matches?.('[popover],[role=dialog],[role=listbox],[role=menu],[role=group],fieldset,[data-testid*=popover],[data-testid*=filter-dropdown]')?previous.root:null;
 const state={id:epoch,url:location.href,mode,name,nodes:new Map(),opener:previous.opener||null,popup:previous.popup||priorRoot,before:previous.before||[],openerKey:previous.openerKey||'',openerName:previous.openerName||'',root:null};
 const output={id:epoch,url:state.url,nodes:[],authenticated:auth.authenticated&&!auth.application,conflict:false};
` + jsLinkedInCriteriaLabel + `
 const equal=(a,b)=>norm(a).toLowerCase()===norm(b).toLowerCase();
 const canonical=text=>name==='Experience level'?({'senior':'Mid-Senior level','entry-level':'Entry level'}[norm(text).toLowerCase()]||text):text;
 const controlKey=el=>el.getAttribute('componentkey')||el.id||'';
 const openerMatches=el=>equal(label(el),name)||(labels||[]).some(option=>equal(canonical(label(el)),option))||(previous.openerName===name&&previous.openerKey&&controlKey(el)===previous.openerKey);
 const pointerTarget=el=>physical(el)&&getComputedStyle(el).pointerEvents!=='none';
 const checkboxTarget=el=>{
  if(pointerTarget(el))return el;
  const labels=el.labels?[...el.labels].filter(pointerTarget):[];if(labels.length===1)return labels[0];
  const explicitName=norm(el.getAttribute('aria-label'));
  for(let parent=el.parentElement,depth=0;parent&&parent!==state.root&&depth++<4;parent=parent.parentElement){
   const controls=[...parent.querySelectorAll('input[type=checkbox],input[type=radio],[role=checkbox],[role=radio]')];
   const named=(el.labels&&[...el.labels].some(label=>parent.contains(label)))||(explicitName&&equal(norm(parent.textContent),explicitName));
   if(controls.length===1&&controls[0]===el&&named&&pointerTarget(parent))return parent;
  }
  return null;
 };
 const popups=()=>[...document.querySelectorAll('[popover],[role=dialog],[role=listbox],[role=menu],[role=group],fieldset,[data-testid*=popover],[data-testid*=filter-dropdown]')].filter(physical);
 const textKind=el=>{if(el.disabled||el.readOnly||el.getAttribute('aria-disabled')==='true')return '';if(el.tagName==='TEXTAREA'||el.tagName==='INPUT'&&['text','search'].includes(el.type))return 'input';return el.getAttribute('role')==='textbox'&&el.isContentEditable?'rich_text':'';};
 const fields=root=>[...root.querySelectorAll('input,textarea,[role=textbox]')].filter(el=>physical(el)&&textKind(el));
 const value=el=>norm(typeof el.value==='string'?el.value:el.innerText||el.textContent);
 const nativeLocationLink=el=>{
  if(!el.matches('a[href]'))return '';
  try{const target=new URL(el.href),current=new URL(location.href);
   if(target.origin!==current.origin||target.protocol!=='https:'||target.username||target.password||target.port&&!['443'].includes(target.port)||!/^\/jobs\/(?:search|search-results)\/?$/.test(target.pathname))return '';
   if(!/^\d{1,20}$/.test(target.searchParams.get('geoId')||'')||target.searchParams.get('keywords')!==current.searchParams.get('keywords')||target.searchParams.get('f_TPR')!==current.searchParams.get('f_TPR'))return '';
   return target.href;
  }catch{return '';}
 };
 const nativeFilterLink=el=>{
  if(!el.matches('a[href]'))return '';
  try{const target=new URL(el.href),current=new URL(location.href);return target.origin===current.origin&&target.protocol==='https:'&&!target.username&&!target.password&&!target.port&&/^\/jobs\/(?:search|search-results)\/?$/.test(target.pathname)&&target.searchParams.get('keywords')===current.searchParams.get('keywords')&&target.searchParams.get('geoId')===current.searchParams.get('geoId')?target.href:'';}catch{return '';}
 };
 const destination=el=>mode==='location_options'?nativeLocationLink(el):mode==='close'?nativeFilterLink(el):'';
 const add=(el,witness,selected,val)=>{const ref='c'+state.nodes.size,kind=mode==='location_input'?textKind(el):'';state.nodes.set(ref,{el,witness,selected,label:label(el),witnessLabel:witness?label(witness):'',root:state.root,kind,destination:destination(el)});output.nodes.push({ref,name:witness?canonical(label(witness)):label(el),selected:!!selected,value:val||'',kind,destination:destination(el)});};
 const roots=[...document.querySelectorAll('[componentkey=JobsSearchFilters],#JobsSearchFilters')].filter(physical);
 const headers=[...document.querySelectorAll('[componentkey=searchResultsHeaderComponent]')].filter(physical);
 if(mode==='opener'){
  const owned=name==='Location'?headers:roots,found=[];
  if(name!=='Location')output.opener_names=[...new Set(owned.flatMap(root=>[...root.querySelectorAll('button,[role=button]')]).filter(physical).map(el=>label(el).slice(0,80)))].slice(0,16);
  for(const root of owned)for(const el of root.querySelectorAll('button,[role=button]'))if(physical(el)&&!el.disabled&&el.getAttribute('aria-disabled')!=='true'&&(name==='Location'?/^Location(?: |$)/i.test(norm(el.getAttribute('aria-label'))):openerMatches(el))&&!found.includes(el))found.push(el);
  output.conflict=found.length>1;
  if(found.length===1){state.openerKey=controlKey(found[0]);state.openerName=name;state.root=found[0].closest(name==='Location'?'[componentkey=searchResultsHeaderComponent]':'[componentkey=JobsSearchFilters],#JobsSearchFilters');const controlled=(found[0].getAttribute('aria-controls')||'').split(/\s+/).filter(Boolean).map(id=>document.getElementById(id)).filter(physical);if(controlled.length===1)state.popup=controlled[0];const expanded=found[0].getAttribute('aria-expanded')==='true'&&!!state.popup&&physical(state.popup);add(found[0],null,expanded);state.before=expanded?[]:popups();if(expanded)state.opener=found[0];}
 }else{
  const opener=state.opener;
  if(!opener||!physical(opener)||!opener.closest(name==='Location'?'[componentkey=searchResultsHeaderComponent]':'[componentkey=JobsSearchFilters],#JobsSearchFilters')){globalThis.__jobifaiLinkedInCriteriaV1=state;return JSON.stringify(output);}
  const controlled=(opener.getAttribute('aria-controls')||'').split(/\s+/).filter(Boolean).map(id=>document.getElementById(id)).filter(physical);
  let candidates=controlled.length?controlled:popups().filter(root=>!state.before.includes(root));
  candidates=candidates.filter(root=>!candidates.some(other=>other!==root&&other.contains(root)));
  if(candidates.length!==1){output.conflict=candidates.length>1;globalThis.__jobifaiLinkedInCriteriaV1=state;return JSON.stringify(output);}
  state.root=candidates[0];state.popup=candidates[0];
  if(mode==='options'){
   const allowed=new Set((labels||[]).map(x=>norm(x).toLowerCase())),seen=new Set();
   for(const el of state.root.querySelectorAll('input[type=checkbox],input[type=radio],[role=checkbox],[role=radio]')){
    const selected=el.checked===true||el.getAttribute('aria-checked')==='true',text=canonical(label(el));
    const target=checkboxTarget(el);
    if(!target)continue;
    if(!allowed.has(text.toLowerCase())){if(selected)output.conflict=true;continue;}
    if(seen.has(text.toLowerCase())){output.conflict=true;continue;}seen.add(text.toLowerCase());add(target,el,selected);
   }
  }else if(mode==='close'){
   const found=[...state.root.querySelectorAll('button,[role=button],a[href]')].filter(el=>physical(el)&&!el.disabled&&el.getAttribute('aria-disabled')!=='true'&&/^(?:Show(?: [0-9,]+)? results|Apply|Done)$/i.test(label(el))&&(!el.matches('a[href]')||nativeFilterLink(el)));
   output.conflict=found.length>1;if(found.length===1)add(found[0],null,false);
  }else if(mode==='location_input'){
   const found=fields(state.root);
   output.conflict=found.length>1;if(found.length===1)add(found[0],null,false,value(found[0]));
   // Native LinkedIn can display an abbreviated current value. Verify its
   // canonical name only through the current header, current geoId and an
   // exact full-name native history link in this freshly owned popup.
   if(found.length===1&&labels&&labels.length===2&&labels[1]&&new URL(location.href).searchParams.get('geoId')===labels[1]&&equal(norm(opener.getAttribute('aria-label')).replace(/\s+\([0-9,.]+ (?:km|mi)\)$/i,''),'Location '+value(found[0]))){
    const links=[...state.root.querySelectorAll('a[href]')].filter(el=>physical(el)&&equal(label(el),labels[0])&&nativeLocationLink(el));
    output.location_verified=links.length===1&&new URL(links[0].href).searchParams.get('geoId')===labels[1];
   }
  }else if(mode==='location_options'){
   const inputs=fields(state.root);
   if(inputs.length!==1||!equal(value(inputs[0]),labels&&labels[0])){output.conflict=true;}else{
    const controlled=(inputs[0].getAttribute('aria-controls')||'').split(/\s+/).filter(Boolean).map(id=>document.getElementById(id)).filter(physical);
    const optionRoots=controlled.length?controlled:[state.root];const found=[];
    for(const root of optionRoots){
     const choices=[...root.querySelectorAll('[role=option]'),...root.querySelectorAll('[componentkey=semanticSearchBoxLocationList] button,[componentkey=semanticSearchBoxLocationList] [role=button]'),...root.querySelectorAll('a[href]')].filter(el=>!el.matches('a[href]')||nativeLocationLink(el));
     for(const el of choices)if(physical(el)&&!el.disabled&&el.getAttribute('aria-disabled')!=='true'&&equal(label(el),labels[0])&&!found.includes(el))found.push(el);
    }
    output.conflict=found.length>1;if(found.length===1){state.root=found[0].closest('[role=listbox],[componentkey=semanticSearchBoxLocationList]')||state.root;add(found[0],null,false);}
   }
  }
 }
 globalThis.__jobifaiLinkedInCriteriaV1=state;return JSON.stringify(output);
}`

const jsLinkedInCriteriaElement = `(epoch,ref)=>{const state=globalThis.__jobifaiLinkedInCriteriaV1,node=state&&state.id===epoch&&state.nodes.get(ref);return node&&node.el&&node.el.isConnected?node.el:null;}`

const jsLinkedInCriteriaClosed = `(allowLocationRebind=false,name="Location")=>{` + jsSearchRecoveryHelpers + jsLinkedInCriteriaLabel + `
 const state=globalThis.__jobifaiLinkedInCriteriaV1;
 if(state?.popup){if(!state.popup.isConnected||!physical(state.popup))return true;return false;}
 if(state?.opener?.isConnected&&physical(state.opener))return state.opener.getAttribute('aria-expanded')==='false';
 if(!allowLocationRebind)return false;
 const auth=searchAuth('linkedin');if(!auth.authenticated||auth.application)return false;
 const roots=name==='Location'?'[componentkey=searchResultsHeaderComponent]':'[componentkey=JobsSearchFilters],#JobsSearchFilters';
 const controls=[...new Set([...document.querySelectorAll(roots)].flatMap(root=>[...root.querySelectorAll('button,[role=button]')]))].filter(el=>{if(!physical(el))return false;const text=label(el).toLowerCase();return name==='Location'?/^Location(?: |$)/i.test(norm(el.getAttribute('aria-label'))):text===name.toLowerCase()||(state?.openerName===name&&state?.openerKey&&(el.getAttribute('componentkey')||el.id||'')===state.openerKey);});
 return controls.length===1&&controls[0].getAttribute('aria-expanded')==='false';
}`

const jsLinkedInCriteriaCheck = `(epoch,ref)=>{` + jsSearchRecoveryHelpers + jsLinkedInCriteriaLabel + `
 const state=globalThis.__jobifaiLinkedInCriteriaV1,node=state&&state.id===epoch&&state.nodes.get(ref),auth=searchAuth('linkedin');
 if(!node||!auth.authenticated||auth.application||!physical(node.el)||!node.root||!node.root.isConnected||!node.root.contains(node.el))return false;
 if(state.mode==='location_options'&&state.url!==location.href)return false;
 if(node.destination&&node.el.href!==node.destination)return false;
 if(node.kind){const el=node.el,kind=el.disabled||el.readOnly||el.getAttribute('aria-disabled')==='true'?'':el.tagName==='TEXTAREA'||el.tagName==='INPUT'&&['text','search'].includes(el.type)?'input':el.getAttribute('role')==='textbox'&&el.isContentEditable?'rich_text':'';if(kind!==node.kind)return false;}
 if(label(node.el)!==node.label)return false;
 if(node.witness&&(!node.witness.isConnected||label(node.witness)!==node.witnessLabel||node.witness.disabled||node.witness.getAttribute('aria-disabled')==='true'||(node.witness.checked===true||node.witness.getAttribute('aria-checked')==='true')!==node.selected))return false;
 if(state.mode==='opener'&&(node.el.getAttribute('aria-expanded')==='true')!==node.selected)return false;
 if(state.mode==='opener')state.opener=node.el;
 return true;
}`
