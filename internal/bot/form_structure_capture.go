package bot

// The registry is local browser state only. A model sees opaque observation refs
// and sanitized UI relationships; it never receives selectors or executable JS.
const jsCaptureOwnedFormStructure = `(known,preserveNativePrefill=false)=>{` + jsLinkedInApplyContainerFn + `
 const normalize=s=>String(s||'').replace(/\s+/g,' ').trim();
 const visible=el=>{if(!el)return false;for(let p=el;p;p=p.parentElement){const s=getComputedStyle(p);if(p.hidden||p.inert||p.getAttribute('aria-hidden')==='true'||s.display==='none'||s.visibility==='hidden'||s.visibility==='collapse'||Number(s.opacity)===0)return false;}const r=el.getBoundingClientRect();return r.width>0&&r.height>0&&r.right>0&&r.left<innerWidth;};
 let scope=resolveApplyFormContainer();
 // Scope discovery on the authenticated native application route does not
 // depend on a particular SEEK navigation-button release.
 if(!scope&&isNativeSeekApplyPage()){
  const mains=[...document.querySelectorAll('main,[role=main]')].filter(visible);
  if(mains.length===1&&mains[0].querySelector('h1,h2,h3'))scope=mains[0];
 }
 if(!scope)return JSON.stringify({epoch:'',nodes:[],scope_found:false});
 if([...scope.querySelectorAll('input')].some(el=>el.type==='password'||el.autocomplete==='one-time-code'||/\b(otp|one.?time|verification.?code|security.?code)\b/i.test([el.name,el.id,el.getAttribute('aria-label')].join(' '))))return JSON.stringify({epoch:'',nodes:[],scope_found:true,auth:true});
 const excluded=el=>el.matches('script,style,noscript,template,nav,[role=navigation],[role=banner]')||el.closest('[id*=captcha i],[class*=captcha i]');
 const nodes=[],elements=[],rawElements=[],rawSeen=new Set(),refs=new Map(),paths=new Map(),portalParents=new Map();let truncated=false,truncationReason='',captureDepth=0;
 const bounded=reason=>{truncated=true;if(!truncationReason)truncationReason=reason;};
 const walk=(el,path,parent,depth=0)=>{
  if(excluded(el)||rawSeen.has(el))return;
  // The projection remains capped at 240 semantic nodes / 60 KiB. A separate
  // finite traversal bound lets decorative wrappers be inspected and omitted.
  captureDepth=Math.max(captureDepth,depth);
  if(rawElements.length>=10000||depth>256){bounded(depth>256?'traversal_depth':'traversal_nodes');return;}
  rawSeen.add(el);rawElements.push(el);paths.set(el,path);
  // Editable rich text is one control, not a source of candidate-filled nodes.
  if(el.isContentEditable)return;
  [...el.children].forEach((child,i)=>walk(child,path+'.'+i,'',depth+1));
  if(el.shadowRoot)[...el.shadowRoot.children].forEach((child,i)=>walk(child,path+'.s'+i,'',depth+1));
  if(el.tagName==='IFRAME'||el.tagName==='FRAME'){try{const body=el.contentDocument&&el.contentDocument.body;if(body)walk(body,path+'.f','',depth+1);}catch(e){}}
 };
 walk(scope,'0','');
 const portals=[];
 const isTypeaheadOwner=el=>el.getAttribute('role')==='combobox'||el.matches('input,textarea')&&['list','both'].includes(el.getAttribute('aria-autocomplete'));
 const owners=rawElements.filter(el=>isTypeaheadOwner(el)&&!el.parentElement?.closest('[role=combobox]'));
 const controlledIDs=el=>[...(el.getAttribute('aria-controls')||'').split(/\s+/),...(el.getAttribute('aria-owns')||'').split(/\s+/)].filter(Boolean);
 for(const owner of owners){
  for(const id of [...new Set(controlledIDs(owner))]){
   const matches=allInDOM(owner.ownerDocument,'[id]').filter(el=>el.id===id);
   if(matches.length!==1||rawSeen.has(matches[0])||matches[0].getAttribute('role')!=='listbox'||owners.filter(el=>controlledIDs(el).includes(id)).length!==1)continue;
   const root=matches[0];portals.push({owner,root,id});portalParents.set(root,owner);walk(root,paths.get(owner)+'.owned'+(portals.length-1),'');
  }
 }
 const referencedIDs=el=>[...controlledIDs(el),...(el.getAttribute('aria-labelledby')||'').split(/\s+/),...(el.getAttribute('aria-describedby')||'').split(/\s+/)].filter(Boolean);
 for(const owner of [...rawElements]){
  const ids=[...(owner.getAttribute('aria-labelledby')||'').split(/\s+/),...(owner.getAttribute('aria-describedby')||'').split(/\s+/)].filter(Boolean);
  for(const id of [...new Set(ids)]){
   const matches=allInDOM(owner.ownerDocument,'[id]').filter(el=>el.id===id);
   if(matches.length!==1||rawSeen.has(matches[0]))continue;
   const root=matches[0];if(root.matches('input,textarea,select,[contenteditable=true],[role=combobox],[role=radio],[role=checkbox]')||root.querySelector('input,textarea,select,[contenteditable=true],[role=combobox],[role=radio],[role=checkbox]'))continue;
   portals.push({owner,root,id});portalParents.set(root,owner);walk(root,paths.get(owner)+'.referenced'+(portals.length-1),'');
  }
 }
 if(rawElements.some(el=>el.tagName==='INPUT'&&(el.type==='password'||el.autocomplete==='one-time-code')))return JSON.stringify({epoch:'',nodes:[],scope_found:true,auth:true});
 const references=new Set(rawElements.flatMap(referencedIDs));
 // Already-scanned native selects retain their complete option catalogue in
 // execution-only evidence. A country selector must not spend one model node
 // per country and crowd out the controls that follow it.
 const compactSelects=new Set(rawElements.filter(el=>el.tagName==='SELECT'&&el.id&&!el.parentElement?.closest('[role=combobox],[role=listbox]')&&rawElements.filter(n=>n.id===el.id).length===1&&(known||[]).some(f=>f.type==='select'&&f.id===el.id&&JSON.stringify((f.options||[]).map(o=>({value:o.value,label:o.label})))===JSON.stringify([...el.options].filter(o=>!o.disabled&&o.value!=='').map(o=>({value:o.value,label:o.text.trim()}))))));
 const optionShape=el=>JSON.stringify([el.tagName,el.value||'',el.textContent,el.label||'',el.disabled,el.hidden,el.id,el.getAttribute('aria-disabled')||'']);
 const catalogue=el=>[...el.querySelectorAll('option,optgroup')];
 const optionBaselines=new Map([...compactSelects].map(el=>[el,catalogue(el).map(option=>({el:option,shape:optionShape(option)}))]));
 const semantic=el=>{
  if(el.matches('option,optgroup')&&compactSelects.has(el.closest('select'))&&!references.has(el.id)&&!['aria-label','aria-labelledby','aria-describedby'].some(key=>normalize(el.getAttribute(key))))return false;
  if(el===scope||portalParents.has(el)||references.has(el.id)||['aria-label','aria-labelledby','aria-describedby'].some(key=>normalize(el.getAttribute(key))))return true;
  if(el.matches('input,textarea,select,option,button,a,fieldset,iframe,frame,[contenteditable]'))return true;
  const role=el.getAttribute('role');if(role&&!['none','presentation','img'].includes(role))return true;
  // Unreferenced display text inside an editable widget is its value, not a
  // new question/control. Keep controls, roles and explicit relationships above
  // while preventing a blank value echo from changing the coverage seal on fill.
  const editor=el.closest('[role=combobox],[role=textbox]');
  if(editor&&editor!==el&&!el.matches('label,legend'))return false;
  if(el.matches('label,legend,p,h1,h2,h3,h4,h5,h6')&&normalize(el.textContent))return true;
  // Labels and static leaf context carry meaning; empty DIV/SPAN wrappers and
  // drawing nodes do not. Real controls inside them are still traversed above.
  if(el.namespaceURI==='http://www.w3.org/2000/svg')return false;
  return !!normalize([...el.childNodes].filter(n=>n.nodeType===3).map(n=>n.textContent).join(' '))||el.tagName==='LABEL'||el.tagName==='LEGEND';
 };
 for(const el of rawElements){if(!semantic(el))continue;if(elements.length>=240){bounded('semantic_nodes');break;}refs.set(el,'n'+elements.length);elements.push(el);}
 const values=rawElements.filter(el=>el.matches('input:not([type=radio]):not([type=checkbox]):not([type=file]),textarea,[contenteditable=true]')).map(el=>normalize(el.isContentEditable?el.textContent:el.value)).filter(Boolean);
 const sanitize=s=>{let out=normalize(s).replace(/[^<>"'\n\r]*?\.(pdf|docx?|rtf|txt)\b/gi,'[document]');for(const value of values)out=out.split(value).join('[value]');return out;};
 const clean=(s,critical=true)=>{let out=sanitize(s);const limit=critical?4096:600;if(out.length>limit){if(critical)bounded('text');out=out.slice(0,limit);}return out;};
 const fullStaticText=el=>{if(el.isContentEditable||el.matches('input,textarea,select,[role=combobox],[role=textbox]'))return '';const clone=el.cloneNode(true);clone.querySelectorAll('input,textarea,select,[contenteditable],[role=combobox],[role=textbox],script,style,noscript,nav,[role=navigation],[role=banner],[id*=captcha i],[class*=captcha i]').forEach(n=>n.remove());return sanitize(clone.textContent);};
 const staticText=el=>!el||el.isContentEditable||el.matches('input,textarea,select,[role=combobox],[role=textbox]')?'':el.matches('button,a,label,legend,p,h1,h2,h3,h4,h5,h6')?text(el,false):clean([...el.childNodes].filter(n=>n.nodeType===3).map(n=>n.textContent).join(' '),false);
 const text=(el,critical=true)=>{if(!el||el.isContentEditable||el.matches('input,textarea,select,[role=combobox],[role=textbox]'))return '';const clone=el.cloneNode(true);clone.querySelectorAll('input,textarea,select,[contenteditable],[role=combobox],[role=textbox],script,style').forEach(n=>n.remove());return clean(clone.textContent,critical);};
 const byID=id=>{const found=allInDOM(scope.ownerDocument,'[id]').filter(el=>el.id===id);return found.length===1&&refs.has(found[0])?found[0]:null;};
 const relation=(el,attr)=>String(el.getAttribute(attr)||'').split(/\s+/).filter(Boolean).map(byID).filter(Boolean);
 const labelFor=el=>{
  const labelled=relation(el,'aria-labelledby');if(labelled.length===1)return labelled[0];if(labelled.length>1)return null;
  if(!el.matches('input,textarea,select,fieldset,[contenteditable]')&&!['group','radiogroup','textbox','combobox','radio','checkbox','switch','slider','spinbutton','listbox'].includes(el.getAttribute('role')))return null;
  const labels=elements.filter(n=>n.tagName==='LABEL'&&n.htmlFor&&n.htmlFor===el.id);if(labels.length===1)return labels[0];if(labels.length>1)return null;
  const enclosing=el.closest('label');if(enclosing&&refs.has(enclosing))return enclosing;
  const previous=el.previousElementSibling;if(previous&&refs.has(previous)&&previous.matches('label,legend,p,h1,h2,h3,h4,h5,h6')&&!previous.querySelector('input,textarea,select,[contenteditable],[role=checkbox],[role=radio],[role=combobox]')&&text(previous,false))return previous;
  return null;
 };
 const customAncestor=el=>{for(let p=el.parentElement;p&&p!==scope;p=p.parentElement)if(['textbox','combobox','radio','checkbox'].includes(p.getAttribute('role')))return p;return null;};
 const ownerGroup=el=>{for(let p=el.parentElement;p;p=p.parentElement){if(refs.has(p)&&(p.tagName==='FIELDSET'||['group','radiogroup'].includes(p.getAttribute('role'))))return p;if(p===scope)break;}return null;};
 const groupLabel=el=>{if(!el||!(el===scope||el.tagName==='FIELDSET'||['group','radiogroup','textbox','combobox','radio','checkbox','switch','slider','spinbutton','listbox'].includes(el.getAttribute('role'))))return null;const labelled=labelFor(el);if(labelled)return labelled;const captions=[...el.children].filter(n=>n.matches('legend,label,p,h1,h2,h3,h4,h5,h6')&&!n.querySelector('input,textarea,select,[contenteditable],[role=radio],[role=checkbox],[role=combobox]')&&text(n,false));return captions.length===1?captions[0]:null;};
 const knownControl=el=>{
  if(el.type==='file')return true;
  if(preserveNativePrefill&&isCurrentNativePrefill(el,scope))return true;
  return (known||[]).some(f=>{
   if(f.id&&el.id===f.id)return true;
   if((f.options||[]).some(o=>o.id&&el.id===o.id))return true;
   if(f.name&&el.name===f.name&&['radio','checkbox'].includes(el.type))return true;
   if(!f.id&&f.type==='text'){
    const inputs=elements.filter(n=>n.matches('input,textarea')&&!['hidden','file','radio','checkbox','submit','button','reset','image'].includes(n.type)&&visible(n));return inputs[f.index]===el;
   }
   return false;
  });
 };
 const roleOptions=el=>{
  const role=el.getAttribute('role');
  if(el.tagName==='SELECT')return [...el.options].filter(n=>refs.has(n)&&!n.disabled&&n.value!=='');
  if(role==='radiogroup')return elements.filter(n=>n.getAttribute('role')==='radio'&&ownerGroup(n)===el);
  if(role==='group')return elements.filter(n=>n.getAttribute('role')==='checkbox'&&ownerGroup(n)===el);
  if(isTypeaheadOwner(el)){
   const lists=[...relation(el,'aria-controls'),...relation(el,'aria-owns')].filter(n=>n.getAttribute('role')==='listbox');
   if(new Set(lists).size!==1)return [];
   return elements.filter(n=>n.getAttribute('role')==='option'&&lists[0].contains(n));
  }
  return [];
 };
 const projectedParent=el=>{
  if(portalParents.has(el))return refs.get(portalParents.get(el))||'';
  for(let p=el.parentElement||(el.getRootNode&&el.getRootNode().host);p;p=p.parentElement||(p.getRootNode&&p.getRootNode().host)){if(refs.has(p))return refs.get(p);if(p===scope)break;}
  try{const frame=el.ownerDocument.defaultView.frameElement;if(frame&&refs.has(frame))return refs.get(frame);}catch(e){}
  return '';
 };
 const describe=el=>{
  const role=el.getAttribute('role')||'',tag=el.tagName.toLowerCase(),type=el.isContentEditable?'contenteditable':el.type||'';
  const options=roleOptions(el).filter(n=>!n.disabled&&n.getAttribute('aria-disabled')!=='true'&&!n.querySelector('input:disabled')),proxyInputs=[...el.querySelectorAll('input:not([type=hidden]),textarea')].filter(n=>refs.has(n));
  const proxy=['textbox','combobox','radio','checkbox'].includes(role)&&proxyInputs.length===1?proxyInputs[0]:null;
  const group=ownerGroup(el),groupCaption=groupLabel(group);
  // Explicit accessible names outrank inferred child captions. A generic
  // native proxy label cannot erase the widget's recipient or qualifiers.
  const explicitName=clean(el.getAttribute('aria-label')||'');
  const ownLabel=el.getAttribute('aria-labelledby')?labelFor(el):explicitName?null:labelFor(el)||groupLabel(el);
  let label=ownLabel?text(ownLabel):clean(el.getAttribute('aria-label')||'');
  if(!label&&(['radio','checkbox','option'].includes(role)||tag==='option'))label=text(el);
  if(!label&&el.matches('input,textarea'))label=clean(el.getAttribute('placeholder')||'');
  const parentCustom=customAncestor(el);
  let editable=!parentCustom&&(el.matches('input:not([type=hidden]):not([type=file]):not([type=submit]):not([type=button]):not([type=reset]):not([type=image]),textarea')||compactSelects.has(el)||el.isContentEditable||['textbox','combobox','radio','checkbox','switch','slider','spinbutton','listbox'].includes(role)||options.length>0);
  if((role==='radio'||role==='checkbox')&&group&&roleOptions(group).includes(el))editable=false;
  if(role==='listbox'&&owners.filter(n=>[...relation(n,'aria-controls'),...relation(n,'aria-owns')].includes(el)).length===1)editable=false;
  const documentControl=type==='file'||!!proxy&&proxy.type==='file'||/^(resume-method|coverLetter-method|document-select-)/.test(el.name||'')||/^make this my default (resume|resum[ée]|résumé|cv)$/i.test(label)||el.id==='follow-company-checkbox'||/follow-company/.test(el.name||'')||isOptionalLinkedInTopChoiceControl(el);
  const help=relation(el,'aria-describedby');
  const data={ref:refs.get(el),path:paths.get(el),parent:projectedParent(el),tag,role,type,text:staticText(el),context_clipped:staticText(el).length===600&&fullStaticText(el).length>600,label,group:groupCaption?text(groupCaption):'',help:help.map(text).join(' '),label_ref:ownLabel?refs.get(ownLabel):'',group_ref:groupCaption?refs.get(groupCaption):'',help_refs:help.map(n=>refs.get(n)),option_refs:undefined,options:options.map(n=>refs.get(n)),proxy:proxy?refs.get(proxy):'',editable,known:knownControl(el)||!!proxy&&knownControl(proxy)&&(known||[]).some(f=>f.id===proxy.id&&clean(f.question)===label)||options.length>0&&options.every(n=>knownControl(n)||[...n.querySelectorAll('input')].some(knownControl)),document:documentControl,required:el.required||el.getAttribute('aria-required')==='true'||!!proxy&&proxy.required,disabled:el.disabled||el.getAttribute('aria-disabled')==='true'||!!proxy&&proxy.disabled,read_only:el.readOnly||el.getAttribute('aria-readonly')==='true',visible:visible(el),max_chars:Number(el.getAttribute('maxlength')||proxy&&proxy.getAttribute('maxlength'))||0,min:el.getAttribute('min')||proxy&&proxy.getAttribute('min')||'',max:el.getAttribute('max')||proxy&&proxy.getAttribute('max')||'',step:el.getAttribute('step')||proxy&&proxy.getAttribute('step')||'',pattern:el.getAttribute('pattern')||proxy&&proxy.getAttribute('pattern')||'',attributes:Object.fromEntries(['inputmode','aria-multiselectable','aria-orientation'].filter(key=>({inputmode:/^(none|text|decimal|numeric|tel|search|email|url)$/, 'aria-multiselectable':/^(true|false)$/, 'aria-orientation':/^(horizontal|vertical)$/}[key]).test(el.getAttribute(key)||'')).map(key=>[key,el.getAttribute(key)]))};
  return Object.fromEntries(Object.entries(data).filter(([key,value])=>value!==undefined&&value!==''&&value!==false&&value!==0&&(!Array.isArray(value)||value.length>0)&&(typeof value!=='object'||Array.isArray(value)||Object.keys(value).length>0)));
 };
 for(const el of elements)nodes.push(describe(el));
 const epoch=String(Date.now())+'-'+Math.random().toString(36).slice(2);
 const referenceBinding=el=>JSON.stringify(['id','name','for','role','aria-label','aria-controls','aria-owns','aria-labelledby','aria-describedby'].map(key=>el.getAttribute(key)||''));
 const longContextBaseline=new Map(elements.filter(el=>fullStaticText(el).length>600).map(el=>[el,fullStaticText(el)]));
 const referenceBaseline=new Map(rawElements.filter(el=>semantic(el)).map(el=>[el,referenceBinding(el)]));
 const intact=()=>{
  if([...optionBaselines].some(([el,baseline])=>{const current=catalogue(el);return !el.isConnected||current.length!==baseline.length||current.some((option,i)=>option!==baseline[i].el||optionShape(option)!==baseline[i].shape);}))return false;
  const all=[],seen=new Set();let bounded=true;
  const visit=(el,depth=0)=>{if(excluded(el)||seen.has(el))return;if(all.length>=10000||depth>256){bounded=false;return;}seen.add(el);all.push(el);if(el.isContentEditable)return;[...el.children].forEach(child=>visit(child,depth+1));if(el.shadowRoot)[...el.shadowRoot.children].forEach(child=>visit(child,depth+1));if(el.tagName==='IFRAME'||el.tagName==='FRAME'){try{const body=el.contentDocument&&el.contentDocument.body;if(body)visit(body,depth+1);}catch(e){}}};
  visit(scope);portals.forEach(p=>{if(p.root.isConnected)visit(p.root);});
  const currentReferences=new Set(all.flatMap(referencedIDs));
  const current=all.filter(el=>semantic(el)||currentReferences.has(el.id));
  return bounded&&[...longContextBaseline].every(([el,text])=>el.isConnected&&fullStaticText(el)===text)&&current.length===elements.length&&current.every((el,i)=>el===elements[i]&&referenceBaseline.get(el)===referenceBinding(el));
 };
 const owns=el=>{for(let n=el;n;){if(n===scope||scope.contains(n))return true;if(portals.some(p=>p.root.isConnected&&p.owner.isConnected&&(n===p.root||p.root.contains(n))&&referencedIDs(p.owner).includes(p.id)&&allInDOM(p.owner.ownerDocument,'[id]').filter(el=>el.id===p.id).length===1))return true;const root=n.getRootNode();if(root.host){n=root.host;continue;}try{const frame=n.ownerDocument&&n.ownerDocument.defaultView.frameElement;if(frame){n=frame;continue;}}catch(e){}return false;}return false;};
 const registry={epoch,scope,elements,refs,describe,options:roleOptions,visible,text,clean,intact,owns,baseline:nodes};
 Object.defineProperty(window,'__jobifaiFormRecovery',{value:registry,writable:true,configurable:true});
 const out={epoch,nodes,scope_found:true,truncated,capture_nodes:rawElements.length,capture_depth:captureDepth,truncation_reason:truncationReason};if(new TextEncoder().encode(JSON.stringify(out)).byteLength>60000){out.truncated=true;out.truncation_reason=out.truncation_reason||'bytes';}
 return JSON.stringify(out);
}`

const jsFormStructureCurrent = `(epoch)=>{` + jsLinkedInApplyContainerFn + `
 const r=window.__jobifaiFormRecovery;
 if(!r||r.epoch!==epoch||!r.scope.isConnected||!r.intact())return false;
 const current=resolveApplyFormContainer();
 if(current&&current!==r.scope)return false;
 return r.elements.every((el,i)=>el.isConnected&&r.owns(el)&&JSON.stringify(r.describe(el))===JSON.stringify(r.baseline[i]));
}`

const jsRecoveredFormTarget = `(epoch,ref,expected)=>{` + jsLinkedInApplyContainerFn + `
 const r=window.__jobifaiFormRecovery;if(!r||r.epoch!==epoch||!r.scope.isConnected||!r.intact())return null;
 const scope=resolveApplyFormContainer();if(scope&&scope!==r.scope)return null;
 const matches=r.elements.filter(el=>r.refs.get(el)===ref);if(matches.length!==1)return null;
 const el=matches[0];if(!el.isConnected||!r.owns(el))return null;
 const node=r.describe(el);
 for(const key of ['tag','role','type','label','group','help','label_ref','group_ref','proxy','required','disabled','read_only','max_chars','min','max','step','pattern'])if((node[key]||'')!==(expected[key]||''))return null;
 if(node.disabled||node.read_only||!node.visible)return null;
 if(JSON.stringify(node.options||[])!==JSON.stringify(expected.options||[])||JSON.stringify(node.attributes||{})!==JSON.stringify(expected.attributes||{}))return null;
 return el;
}`

const jsRetainKnownFormFields = `(known,recoveredRefs)=>{
 const r=window.__jobifaiFormRecovery;if(!r)return JSON.stringify([]);
 const covered=new Set(recoveredRefs);
 const recoveredOwners=r.elements.filter(el=>covered.has(r.refs.get(el))&&r.describe(el).editable);
 const represented=el=>covered.has(r.refs.get(el))||recoveredOwners.some(owner=>owner.contains(el));
 const indices=[];
 (known||[]).forEach((f,index)=>{
  if(f.type==='file'||f.documentKind&&f.documentKind!=='unknown'){indices.push(index);return;}
  const ids=[f.id,...(f.options||[]).map(o=>o.id)].filter(Boolean);
  const matches=r.elements.filter(el=>ids.includes(el.id)||ids.includes(el.getAttribute('data-seek-cb-id')));
  if(!matches.length||matches.some(el=>!represented(el)))indices.push(index);
 });
 return JSON.stringify(indices);
}`

// Browser IDs remain in the ordinary in-memory scanner identity, so existing
// education/document ownership checks can bind recovered controls to their row.
// They are not part of recovery model evidence or reusable definitions.
const jsRecoveredFormIdentities = `()=>{
 const r=window.__jobifaiFormRecovery;if(!r)return JSON.stringify({});
 return JSON.stringify(Object.fromEntries(r.elements.map(el=>[r.refs.get(el),el.id||''])));
}`
