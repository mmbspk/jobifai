package bot

const jsLinkedInCriteriaCapture = `(epoch,mode,name,labels)=>{` + jsSearchRecoveryHelpers + `
 const previous=globalThis.__jobifaiLinkedInCriteriaV1||{},auth=searchAuth('linkedin');
 const state={id:epoch,url:location.href,mode,name,nodes:new Map(),opener:previous.opener||null,before:previous.before||[],root:null};
 const output={id:epoch,url:state.url,nodes:[],authenticated:auth.authenticated&&!auth.application,conflict:false};
 const label=el=>norm(el.getAttribute('aria-label')||((el.labels&&[...el.labels].map(x=>x.textContent).join(' '))||el.textContent)).replace(/^Filter by /i,'').replace(/\s*\([0-9,]+\)$/,'');
 const equal=(a,b)=>norm(a).toLowerCase()===norm(b).toLowerCase();
 const popups=()=>[...document.querySelectorAll('[popover],[role=dialog],[role=listbox],[role=menu],[role=group],fieldset,[data-testid*=popover],[data-testid*=filter-dropdown]')].filter(physical);
 const textKind=el=>{if(el.disabled||el.readOnly||el.getAttribute('aria-disabled')==='true')return '';if(el.tagName==='TEXTAREA'||el.tagName==='INPUT'&&['text','search'].includes(el.type))return 'input';return el.getAttribute('role')==='textbox'&&el.isContentEditable?'rich_text':'';};
 const fields=root=>[...root.querySelectorAll('input,textarea,[role=textbox]')].filter(el=>physical(el)&&textKind(el));
 const value=el=>norm(typeof el.value==='string'?el.value:el.innerText||el.textContent);
 const add=(el,witness,selected,val)=>{const ref='c'+state.nodes.size,kind=mode==='location_input'?textKind(el):'';state.nodes.set(ref,{el,witness,selected,label:label(el),root:state.root,kind});output.nodes.push({ref,name:witness?label(witness):label(el),selected:!!selected,value:val||'',kind});};
 const roots=[...document.querySelectorAll('[componentkey=JobsSearchFilters],#JobsSearchFilters')].filter(physical);
 const headers=[...document.querySelectorAll('[componentkey=searchResultsHeaderComponent]')].filter(physical);
 if(mode==='opener'){
  const owned=name==='Location'?headers:roots,found=[];
  for(const root of owned)for(const el of root.querySelectorAll('button,[role=button]'))if(physical(el)&&!el.disabled&&el.getAttribute('aria-disabled')!=='true'&&(name==='Location'?/^Location(?: |$)/i.test(norm(el.getAttribute('aria-label'))):equal(label(el),name))&&!found.includes(el))found.push(el);
  output.conflict=found.length>1;
  if(found.length===1){state.root=found[0].closest(name==='Location'?'[componentkey=searchResultsHeaderComponent]':'[componentkey=JobsSearchFilters],#JobsSearchFilters');const expanded=found[0].getAttribute('aria-expanded')==='true';add(found[0],null,expanded);state.before=expanded?[]:popups();if(expanded)state.opener=found[0];}
 }else{
  const opener=state.opener;
  if(!opener||!physical(opener)||!opener.closest(name==='Location'?'[componentkey=searchResultsHeaderComponent]':'[componentkey=JobsSearchFilters],#JobsSearchFilters')){globalThis.__jobifaiLinkedInCriteriaV1=state;return JSON.stringify(output);}
  const controlled=(opener.getAttribute('aria-controls')||'').split(/\s+/).filter(Boolean).map(id=>document.getElementById(id)).filter(physical);
  let candidates=controlled.length?controlled:popups().filter(root=>!state.before.includes(root));
  candidates=candidates.filter(root=>!candidates.some(other=>other!==root&&other.contains(root)));
  if(candidates.length!==1){output.conflict=candidates.length>1;globalThis.__jobifaiLinkedInCriteriaV1=state;return JSON.stringify(output);}
  state.root=candidates[0];
  if(mode==='options'){
   const allowed=new Set((labels||[]).map(x=>norm(x).toLowerCase())),seen=new Set();
   for(const el of state.root.querySelectorAll('input[type=checkbox],input[type=radio],[role=checkbox],[role=radio]')){
    const selected=el.checked===true||el.getAttribute('aria-checked')==='true',text=label(el);
    const targets=el.labels?[...el.labels].filter(physical):[];let target=physical(el)?el:(targets.length===1?targets[0]:null);
    if(!target)continue;
    if(!allowed.has(text.toLowerCase())){if(selected)output.conflict=true;continue;}
    if(seen.has(text.toLowerCase())){output.conflict=true;continue;}seen.add(text.toLowerCase());add(target,el,selected);
   }
  }else if(mode==='close'){
   const found=[...state.root.querySelectorAll('button,[role=button]')].filter(el=>physical(el)&&!el.disabled&&/^(?:Show(?: [0-9,]+)? results|Apply|Done)$/i.test(label(el)));
   output.conflict=found.length>1;if(found.length===1)add(found[0],null,false);
  }else if(mode==='location_input'){
   const found=fields(state.root);
   output.conflict=found.length>1;if(found.length===1)add(found[0],null,false,value(found[0]));
  }else if(mode==='location_options'){
   const inputs=fields(state.root);
   if(inputs.length!==1||!equal(value(inputs[0]),labels&&labels[0])){output.conflict=true;}else{
    const controlled=(inputs[0].getAttribute('aria-controls')||'').split(/\s+/).filter(Boolean).map(id=>document.getElementById(id)).filter(physical);
    const optionRoots=controlled.length?controlled:[state.root];const found=[];
    for(const root of optionRoots){
     const choices=[...root.querySelectorAll('[role=option]'),...root.querySelectorAll('[componentkey=semanticSearchBoxLocationList] button,[componentkey=semanticSearchBoxLocationList] [role=button]')];
     for(const el of choices)if(physical(el)&&!el.disabled&&el.getAttribute('aria-disabled')!=='true'&&equal(label(el),labels[0])&&!found.includes(el))found.push(el);
    }
    output.conflict=found.length>1;if(found.length===1){state.root=found[0].closest('[role=listbox],[componentkey=semanticSearchBoxLocationList]')||state.root;add(found[0],null,false);}
   }
  }
 }
 globalThis.__jobifaiLinkedInCriteriaV1=state;return JSON.stringify(output);
}`

const jsLinkedInCriteriaElement = `(epoch,ref)=>{const state=globalThis.__jobifaiLinkedInCriteriaV1,node=state&&state.id===epoch&&state.nodes.get(ref);return node&&node.el&&node.el.isConnected?node.el:null;}`

const jsLinkedInCriteriaClosed = `()=>{const state=globalThis.__jobifaiLinkedInCriteriaV1;return !!state&&!!state.opener&&state.opener.isConnected&&state.opener.getAttribute('aria-expanded')==='false';}`

const jsLinkedInCriteriaCheck = `(epoch,ref)=>{` + jsSearchRecoveryHelpers + `
 const state=globalThis.__jobifaiLinkedInCriteriaV1,node=state&&state.id===epoch&&state.nodes.get(ref),auth=searchAuth('linkedin');
 if(!node||!auth.authenticated||auth.application||!physical(node.el)||!node.root||!node.root.isConnected||!node.root.contains(node.el))return false;
 if(state.mode==='location_options'&&state.url!==location.href)return false;
 if(node.kind){const el=node.el,kind=el.disabled||el.readOnly||el.getAttribute('aria-disabled')==='true'?'':el.tagName==='TEXTAREA'||el.tagName==='INPUT'&&['text','search'].includes(el.type)?'input':el.getAttribute('role')==='textbox'&&el.isContentEditable?'rich_text':'';if(kind!==node.kind)return false;}
 const label=el=>norm(el.getAttribute('aria-label')||((el.labels&&[...el.labels].map(x=>x.textContent).join(' '))||el.textContent)).replace(/^Filter by /i,'').replace(/\s*\([0-9,]+\)$/,'');
 if(label(node.el)!==node.label)return false;
 if(node.witness&&(!node.witness.isConnected||(node.witness.checked===true||node.witness.getAttribute('aria-checked')==='true')!==node.selected))return false;
 if(state.mode==='opener'&&(node.el.getAttribute('aria-expanded')==='true')!==node.selected)return false;
 if(state.mode==='opener')state.opener=node.el;
 return true;
}`
