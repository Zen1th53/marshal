const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
class Element {
 constructor(tag) { this.tag=tag; this.children=[];this.attrs={};this.value='';this.checked=false;this.scrollHeight=150;this.style={setProperty(){}}; }
 get textContent(){return this.text ?? this.children.map(c=>c.textContent).join('');}
 set textContent(value){this.text=value;this.children=[];}
 appendChild(n) {n.parentNode=this;n.ownerSVGElement=this.tag==='svg'?this:this.ownerSVGElement;this.children.push(n);return n;}
 addEventListener(k,f) {this.listeners=this.listeners||{};this.listeners[k]=f;}
 setAttribute(k,v) {this.attrs[k]=v;}
 getAttribute(k) {return this.attrs[k]===undefined?null:this.attrs[k];}
 get classList() {const self=this;return {toggle(name,on){const names=new Set(String(self.attrs.class||'').split(' ').filter(Boolean));if(on)names.add(name);else names.delete(name);self.attrs.class=[...names].join(' ');}};}
 querySelectorAll(selector) {const keys=selector.split(',').map(s=>s.trim().slice(1,-1));const out=[];const walk=n=>n.children.forEach(c=>{if(keys.some(k=>c.attrs[k]!==undefined))out.push(c);walk(c);});walk(this);return out;}
 getBoundingClientRect() {return {left:0,top:0,right:320,bottom:500,width:320,height:500};}
 get firstChild() {return this.children[0];}
 removeChild(n) {this.children.splice(this.children.indexOf(n),1);}
 replaceChildren() {this.children=[];}
 remove() {this.removed=true;}
 focus() {this.focused=true;}
 contains(n) {return n===this || this.children.some(c=>c.contains(n));}
}
const nodes=new Map(), events={};const $=id=>{if(!nodes.has(id))nodes.set(id,new Element('div'));return nodes.get(id);};
const document={createTextNode:text=>Object.assign(new Element('#text'),{textContent:text}),createElement:tag=>new Element(tag),createElementNS:(_,tag)=>new Element(tag),addEventListener:(k,f)=>events[k]=f};
const source=fs.readFileSync('page/app.js','utf8');
const html=fs.readFileSync('page/index.html','utf8');
const context=vm.createContext({show:(id,on)=>{$(id).hidden=!on;},dismissCommandFailure(){},document,$,Set,setTimeout,window:{innerWidth:320,innerHeight:500,addEventListener(){}},evGet:()=>Promise.resolve({ok:true,d:{}})});
vm.runInContext(source.slice(source.indexOf('  function appendSaysInline('),source.indexOf('  function renderSaysBody(')),context);
vm.runInContext(source.slice(source.indexOf('  // ---- Accepted architecture workspace'),source.indexOf('  // ---- Architecture ---')),context);
context.snapshot={notice:'HEAD',layouts:{architecture:{width:1200,height:700,nodes:[{id:'api',x:10,y:10,width:200,height:100}],edges:[]}}, findings:{api:[{title:'<script>unsafe</script>',severity:'error',source:'conformance',status:'open',evidence:'api.go:3'}]},areas:{}};
vm.runInContext('awSnapshot=snapshot;awDraw()',context);
assert.match(html, /id="aw-toolbar"[^>]* hidden/);
assert.equal($('aw-toolbar').hidden,false,'toolbar appears when the diagram is available');
assert.equal($('aw-lifecycle').hidden,true,'lifecycle picker is only useful in Logic mode');
assert.match(html, /id="aw-load" class="ghost"/);
// No live check: no badge. A drifted workspace shows its state and reason,
// and no state ever reads as verified.
assert.equal($('aw-drift').hidden,true,'badge shown without a check');
context.snapshot.drift={state:'DRIFTED',reason:'1 drift finding(s) recorded by Manual runs and not closed.',head_findings:0,manual_findings:1};
vm.runInContext('awDraw()',context);
assert.equal($('aw-drift').hidden,false);assert.equal($('aw-drift').attrs['data-state'],'DRIFTED');
assert.ok($('aw-drift').textContent.startsWith('DRIFTED · 1 drift finding'),$('aw-drift').textContent);
context.snapshot.drift={state:'PARTIAL',reason:'No drift found.',head_findings:0,manual_findings:0};
vm.runInContext('awDraw()',context);
assert.equal($('aw-drift').attrs['data-state'],'PARTIAL');assert.ok(!/verified/i.test($('aw-drift').textContent.split(' · ')[0]));
// Three figures beside the state show how coarse the grouping is.
assert.equal($('aw-grouping').hidden,true,'grouping shown without figures');
context.snapshot.drift.grouping={parts:14,largest_part:'store',largest_share:62,crossing_share:40,directory_uses:120,structure_only:true};
vm.runInContext('awDraw()',context);
assert.equal($('aw-grouping').hidden,false);
assert.equal($('aw-grouping').textContent,'14 parts · largest part (store) holds 62% of the source files · 40% of uses between directories cross a part boundary · structure only: no part is described yet');
assert.equal($('aw-grouping').attrs['data-coarse'],'true');
context.snapshot.drift.grouping={parts:12,largest_part:'<b>api</b>',largest_share:21,crossing_share:0,directory_uses:0};
vm.runInContext('awDraw()',context);
assert.equal($('aw-grouping').textContent,'12 parts · largest part (<b>api</b>) holds 21% of the source files · no use between directories was read');
assert.equal($('aw-grouping').attrs['data-coarse'],'false');
// Dependencies the code no longer uses are counted there, as out of date.
context.snapshot.drift.sync=2;vm.runInContext('awDraw()',context);
assert.ok($('aw-grouping').textContent.endsWith(' · 2 accepted dependencies are no longer used by the code (not a failure)'),$('aw-grouping').textContent);
assert.equal($('aw-drift').attrs['data-state'],'PARTIAL','a sync item changed the state');
delete context.snapshot.drift.sync;
// The offer of a generated revision says what it would settle; its buttons
// come from the action the Board offers, and a new use stays the owner's.
$('aw-revision').hidden=false;
assert.equal($('aw-revision-offer').hidden,true,'offer shown with nothing to settle');
const offered=[];context.teamButton=(cap,label,value)=>{offered.push([cap.op,label,value]);return new Element('button');};
context.snapshot.drift.revision={unused:2,emptied:1,unowned:3,anchors:1};vm.runInContext('awDraw()',context);
assert.equal($('aw-revision-offer').hidden,false);
assert.equal($('aw-revision-text').textContent,'The code moved on from the accepted architecture. Marshal can write the next revision from the code, with no model: it keeps the grouping, names and texts and drops 2 dependencies no import uses any more, removes 1 part with no source file left, adds parts for 3 source files no part owns, marks 1 cited place that is gone for review. You review the revision before any Accept; nothing changes until then.');
assert.equal($('aw-revision-acts').children.length,0,'a button with no action offered');
vm.runInContext('awSyncCap={op:"team/architecture.sync",target:{kind:"team",id:"architecture"}};awDraw()',context);
assert.deepEqual(offered,[['team/architecture.sync','Review generated revision','review']]);
assert.equal($('aw-revision-acts').children[0].className,'primary');
offered.length=0;context.snapshot.drift.revision={new_uses:2,unused:1};vm.runInContext('awDraw()',context);
assert.ok($('aw-revision-text').textContent.includes("2 uses of another part are not allowed by the accepted architecture. That is your decision, not Marshal's: allow them in the revision if the code needs them."),$('aw-revision-text').textContent);
assert.deepEqual(offered,[['team/architecture.sync','List the new uses','review'],['team/architecture.sync','Allow them and review generated revision','allow']]);
assert.equal($('aw-revision-acts').children[0].className,'primary','inspect the new uses first');
assert.notEqual($('aw-revision-acts').children[1].className,'primary','allowing new uses is secondary');
offered.length=0;context.snapshot.drift.revision={adoption:true};vm.runInContext('awDraw()',context);
assert.ok($('aw-revision-text').textContent.startsWith('This architecture was accepted before Marshal held architectures to exact ownership.'),$('aw-revision-text').textContent);
assert.deepEqual(offered,[['team/architecture.sync','Review generated revision','review']]);
delete context.snapshot.drift.revision;vm.runInContext('awSyncCap=null;awDraw()',context);
assert.equal($('aw-revision-offer').hidden,true,'offer kept after the code matched again');
assert.equal($('aw-revision').hidden,false,'the history picker stays visible without an offer');
delete context.snapshot.drift;vm.runInContext('awDraw()',context);
assert.equal($('aw-grouping').hidden,true,'grouping kept after the check went away');
const svg=$('aw-views').children[0].children[0];assert.equal(svg.attrs.width,1200,'natural size shrank');
const group=svg.children[1].children[0];assert.equal(group.attrs.tabindex,0);
group.onkeydown({key:'Enter',preventDefault(){},stopPropagation(){}});
assert.equal(svg.children.at(-1).tag,'foreignObject');
const popup=svg.children.at(-1);assert.ok(popup.attrs.x>=0);assert.ok(popup.attrs.x+popup.attrs.width<=320,'popover not clamped');
assert.equal(popup.children[0].children[2].children[0].children[0].textContent,'<script>unsafe</script>');
events.keydown({key:'Escape'});assert.equal(popup.removed,true);
group.onclick({stopPropagation(){}});events.click({target:new Element('div')});assert.equal(svg.children.at(-1).removed,true);
vm.runInContext('awSeverity="warning"',context);vm.runInContext('awDraw()',context);let current=$('aw-views').children[0].children[0].children[1].children[0];assert.ok(current.children.some(c=>c.attrs.class==='aw-block')&&!current.children.some(c=>c.attrs.class?.includes('aw-marker-group')),'severity filter keeps the block and hides the other severity marker');
vm.runInContext('awOnly=true',context);vm.runInContext('awDraw()',context);assert.equal($('aw-views').children[0].children[0].children[0].children.length,0,'problem-only did not hide clean node');

// Severity and problem-place filtering also apply to exact edge markers.
vm.runInContext('awOnly=false;awSeverity=""',context);
context.snapshot.layouts.architecture.edges=[{id:'api--data',points:[[10,20],[300,20]],label_at:[100,20],caption:'queries'}];
context.snapshot.findings['api--data']=[{title:'edge mismatch',severity:'warning',source:'reviewer',status:'open',evidence:'api.go:8'}];
vm.runInContext('awDraw()',context);
const edgeDrawing=$('aw-views').children[0].children[0].children[1];
const edgeMarker=edgeDrawing.children.find(c=>c.attrs['aria-label']==='queries: 1 findings');
assert.ok(edgeMarker,'exact edge marker missing');edgeMarker.onkeydown({key:'Enter',preventDefault(){},stopPropagation(){}});
assert.equal($('aw-views').children[0].children[0].children.at(-1).children[0].children[1].textContent,'api--data');
$('aw-views').children[0].children[0].children.at(-1).children[0].children[0].onclick();
assert.equal(vm.runInContext('awPopup',context),null,'close button failed');

assert.equal(popup.attrs.height,154,'popover should fit content');
assert.equal(popup.children[0].attrs['data-side'],'left','popover should flip when right has no room');
$('aw-severity-error').onclick();assert.equal(vm.runInContext('awSeverity',context),'error');
$('aw-only').onclick();assert.equal(vm.runInContext('awOnly',context),true);

context.snapshot=require('./architecture-fixture.cjs');
vm.runInContext('awOnly=false;awSeverity="";awSnapshot=snapshot;awDraw()',context);
assert.equal($('aw-views').children.length,6);
const root=$('aw-views').children[0].children[0].children[0];
assert.equal(root.attrs['aria-label'],'Commerce platform: 1 findings');
assert.ok(!JSON.stringify($('aw-views').children.filter(c=>c.children.length).map(c=>c.children[0].attrs)).includes('Unplaced'));

// Geometry is measured at the clicked block, with left flip and viewport clamp.
const testSVG=new Element('svg'), viewport=new Element('div'), anchor=new Element('g');
viewport.appendChild(testSVG);
viewport.getBoundingClientRect=()=>({left:10,top:20,right:1010,bottom:720});
testSVG.getBoundingClientRect=()=>({left:10,top:20,width:1000,height:700});
anchor.getBoundingClientRect=()=>({left:50,top:140,right:250,bottom:230,height:90});
context.testSVG=testSVG;context.anchor=anchor;context.window.innerWidth=1200;context.window.innerHeight=800;
vm.runInContext('awOpen(testSVG,anchor,"checkout",snapshot.findings.checkout)',context);
assert.equal(testSVG.children.at(-1).attrs.x,248,'popup should open right of block');
assert.equal(testSVG.children.at(-1).attrs.y,120,'popup should align with block top');
anchor.getBoundingClientRect=()=>({left:800,top:650,right:1000,bottom:740,height:90});
vm.runInContext('awOpen(testSVG,anchor,"checkout",snapshot.findings.checkout)',context);
assert.equal(testSVG.children.at(-1).attrs.x,422,'popup should flip left');
assert.ok(testSVG.children.at(-1).attrs.y+testSVG.children.at(-1).attrs.height<=700,'popup should clamp vertically');
context.window.innerWidth=390;
viewport.getBoundingClientRect=()=>({left:10,top:20,right:370,bottom:720});
vm.runInContext('awOpen(testSVG,anchor,"checkout",snapshot.findings.checkout)',context);
assert.ok(testSVG.children.at(-1).attrs.x+testSVG.children.at(-1).attrs.width<=360,'popup should stay in visible scroll area');

const currentPopup=testSVG.children.at(-1);
$('aw-views').listeners.scroll({target:currentPopup.children[0]});
assert.equal(currentPopup.removed,undefined,'internal scrolling must keep the popover open');
$('aw-views').listeners.scroll({target:viewport});
assert.equal(currentPopup.removed,true,'diagram scrolling should dismiss stale positioning');

// Captions and findings badges fit between adjacent blocks at natural size.
const serviceDrawing=$('aw-views').children[2].children[0].children[1];
const charge=serviceDrawing.children.find(c=>c.attrs['aria-label']==='charge: 1 findings');
assert.equal(charge.children.find(c=>c.tag==="rect").attrs.class,'aw-edge-pill');
assert.equal(charge.children.find(c=>c.tag==="rect").attrs.x+charge.children.find(c=>c.tag==="rect").attrs.width/2,270);
assert.ok(charge.children.find(c=>c.tag==="rect").attrs.x>=230);
assert.ok(charge.children.find(c=>c.tag==="rect").attrs.x+charge.children.find(c=>c.tag==="rect").attrs.width<=310);
assert.ok(charge.children[charge.children.length-1].children[0].attrs.cy-11>=charge.children.find(c=>c.tag==="rect").attrs.y+charge.children.find(c=>c.tag==="rect").attrs.height);
context.snapshot.layouts.architecture.edges=[{id:'routed',points:[[330,130],[350,130],[350,230]],label_at:[340,130],caption:'route'}];
vm.runInContext('awDraw()',context);
const routed=$('aw-views').children[0].children[0].children[1].children.find(c=>c.attrs['aria-label']==='route: 0 findings');
assert.equal(routed.children.find(c=>c.tag==="rect").attrs.x+routed.children.find(c=>c.tag==="rect").attrs.width/2,350);
assert.equal(routed.children.find(c=>c.tag==="rect").attrs.y+13,180);

// A clean area still receives a plane, and findings use circular severity markers.
context.snapshot.areas={};
vm.runInContext('awSnapshot=snapshot;awDraw()',context);
const overview=$('aw-views').children[0].children[0];
const cleanArea=overview.children[1].children.find(c=>c.attrs['aria-label']==='experience: 0 findings');
assert.ok(cleanArea.attrs.class.includes('aw-zone'),'area styling must use membership, not findings');
assert.equal(cleanArea.children.find(c=>c.tag==="rect").attrs.class,'aw-plane');
assert.equal(cleanArea.children[2].attrs.class,'aw-tag');
const checkout=$('aw-views').children[1].children[0].children[1].children.find(c=>c.attrs['aria-label']==='checkout: 1 findings');
const marker=checkout.children.at(-1);
assert.ok(marker.attrs.class.includes('aw-error'));
assert.equal(marker.children[0].tag,'circle');
assert.equal(marker.children[1].textContent,'!');
assert.equal(marker.children[3].textContent,1);
checkout.onclick({stopPropagation(){}});
const checkoutBox=$('aw-views').children[1].children[0].children.at(-1).children[0];
const card=checkoutBox.children.find(n=>n.className==='aw-finding-list').children[0];
// The popover names what was selected: kind, purpose, dependencies and files.
const facts=checkoutBox.children.find(n=>n.className==='aw-details');
const factText=Object.fromEntries(facts.children.filter((_,i)=>i%2===0).map((dt,i)=>[dt.textContent,facts.children[2*i+1].textContent]));
assert.deepEqual({...factText},{'Kind':'component','Purpose':'Cart and checkout flow','Depends on':'none','Used by':'web','Files':'web/checkout/'});
// Selecting it lights it and the connection from web; the rest dims.
const subSVG=$('aw-views').children[1].children[0];
assert.ok(subSVG.attrs.class.includes('aw-focusing'));
const keyed=k=>walk(subSVG).find(n=>n.attrs['data-arch-key']===k);
assert.ok(keyed('checkout').attrs.class.includes('aw-chosen'));
assert.ok(keyed('web').attrs.class.includes('aw-lit')&&keyed('web--checkout').attrs.class.includes('aw-lit'));
assert.ok(walk(subSVG).find(n=>n.attrs['data-arch-edge']==='web--checkout').attrs.class.includes('aw-lit'));
assert.ok(!keyed('account').attrs.class.includes('aw-lit'),'unrelated part must dim');
events.keydown({key:'Escape'});
assert.ok(!subSVG.attrs.class.includes('aw-focusing')&&!keyed('checkout').attrs.class.includes('aw-chosen'),'Esc clears the selection');
checkout.onclick({stopPropagation(){}});
assert.equal(card.children[2].textContent,'error');
assert.equal(card.children[3].attrs['data-status'],'open');
assert.ok(card.children[4].textContent.includes('web/checkout/cart.ts:42'));
const serviceEdge=$('aw-views').children[2].children[0].children[1].children.find(c=>c.tag==='polyline');
assert.ok(serviceEdge.attrs.class.includes('aw-problem'));
assert.equal(serviceEdge.attrs['marker-end'],'url(#aw-arrow-sub:services-problem)');
// Stored area membership and owner assertions render without HTML interpretation.
context.snapshot.records={elements:{a:{id:'a',kind:'area',key:'area:experience',tombstone:false}},notes:{n:{id:'n',anchor:'a',text:'<b>Review scope</b>'}}};
vm.runInContext('awOpen(testSVG,anchor,"experience",[],null,true)',context);
const durableBox=testSVG.children.at(-1).children[0];
assert.ok(durableBox.children.some(n=>String(n.textContent).includes('Explicit members: web, checkout, account')));
assert.ok(durableBox.children.some(n=>n.textContent==='Owner note: <b>Review scope</b>'));
assert.ok(durableBox.children.some(n=>n.tag==='textarea'));

// Functions are independent of problem severity and lifecycle, with worst-status rollup.
context.snapshot.functions={api:[{id:'read',title:'Read data',status:'works'},{id:'write',title:'Write data',status:'stub'}]};
vm.runInContext('awSnapshot=snapshot;awOnly=false;awSeverity="";awStatus="";awKind="functions";awSearch="";awDraw()',context);
assert.equal(vm.runInContext('awItems("api").length',context),0);
assert.equal(vm.runInContext('awFunctions("api").length',context),2);
function walk(n) { return [n,...n.children.flatMap(walk)]; }
let functionGroup=walk($('aw-views')).find(n=>n.attrs['data-arch-key']==='api');
let dot=functionGroup.children.find(n=>String(n.attrs.class).includes('aw-function-dot'));
assert.ok(dot.attrs.class.includes('stub'));
assert.equal(dot.children[0].textContent,'2 functions · stub');
vm.runInContext('awStatus="works"',context);
assert.equal(vm.runInContext('awFunctions("api").length',context),1);
vm.runInContext('awStatus="";awSearch="write"',context);
assert.equal(vm.runInContext('awFunctions("api").length',context),1);
context.snapshot.findings.api=[{title:'Needs migration',status:'planned',severity:'warning'}];
vm.runInContext('awKind="problems";awSearch="";awStatus="verified"',context);
assert.equal(vm.runInContext('awItems("api").length',context),0,'planned must never match verified');
vm.runInContext('awStatus="planned"',context);
assert.equal(vm.runInContext('awItems("api").length',context),1);
vm.runInContext('awSearch="migration"',context);
assert.equal(vm.runInContext('awItems("api").length',context),1);

// Durable deep links resolve a renamed key and open that element.
context.location={hash:'#arch-durable-api'};
context.snapshot.records={elements:{'durable-api':{id:'durable-api',key:'api',kind:'block'}},notes:{}};
let opened=false;
$('aw-views').querySelectorAll=()=>[{getAttribute:()=> 'api',scrollIntoView(){},onclick(){opened=true;}}];
vm.runInContext('awDeepLink()',context);
assert.equal(opened,true);

$("aw-kind-functions").onclick();assert.equal(vm.runInContext("awKind",context),"functions");assert.equal($("aw-kind-functions").attrs["aria-pressed"],"true");
$("aw-kind-all").onclick();
const statusSelect=html.match(/<select id="aw-status">([\s\S]*?)<\/select>/);
assert.ok(statusSelect,'a single status select replaces the status pills');
const statusValues=[...statusSelect[1].matchAll(/<option value="([^"]*)"/g)].map(m=>m[1]);
assert.deepEqual(statusValues,['','open','planned','fixing','fixed','verified','works','partial','stub','dead','unknown']);
for (const value of [...statusValues.slice(1), '']) {
 const select=$('aw-status');select.value=value;select.onchange();
 assert.equal(vm.runInContext('awStatus',context),value);
}
// Frozen revisions expose evidence and suppress all owner mutation controls.
context.snapshot.read_only=true;
context.snapshot.baseline={commit:'abc123',dirty_digest:'clean',build_tags:[]};
context.snapshot.evidence_refs=[{id:'receipt',source:'src/api.go:3',digest:'sha256:receipt'}];
context.snapshot.coverage=[{scope:'project',status:'unknown'}];
vm.runInContext('awSnapshot=snapshot;awDraw()',context);
assert.ok($('aw-evidence').children.some(n=>n.textContent.includes('src/api.go:3')));
vm.runInContext('awOpen(testSVG,anchor,"checkout",snapshot.findings.checkout)',context);
assert.ok(!testSVG.children.at(-1).children[0].children.some(n=>n.textContent==='Preview owner note'));
assert.equal(typeof $('aw-revision').onchange,'function');

// Logic steps, states and guarded transitions share exact overlay anchors.
context.snapshot={notice:'logic',layouts:{architecture:{width:900,height:300,nodes:[{id:'tasks',x:40,y:40,width:240,height:90}],edges:[]}},findings:{state:[{title:'State finding',severity:'warning',status:'open'}],step:[{title:'Step finding',severity:'error',status:'open'}],transition:[{title:'Guard finding',severity:'error',status:'planned'}]},areas:{},logic:{source:'Known transition table',links:{tasks:['lanes','machine']},kinds:{state:'state',step:'lane step',transition:'transition'},labels:{state:'Ready',step:'Worker: claim'},layouts:{lanes:{width:1400,height:600,nodes:[{id:'step',x:100,y:100,width:240,height:76}],edges:[]},machine:{width:1800,height:900,nodes:[{id:'state',x:80,y:80,width:240,height:76}],edges:[{id:'transition',points:[[200,156],[200,300],[600,300]],label_at:[400,300],caption:'matching commit'}]}}}};
vm.runInContext('awSnapshot=snapshot;awMode="hybrid";awOnly=false;awSeverity="";awSearch="";awStatus="";awDraw()',context);
$('aw-views').children[0].children[0].children[1].children[0].onclick({stopPropagation(){}});
assert.equal(vm.runInContext('awMode',context),'logic');
assert.equal($('aw-lifecycle').hidden,false);
assert.equal($('aw-views').children[0].children[0].attrs.width,1400);
for (const [view,key] of [['lanes','step'],['machine','state'],['machine','transition']]) {
 context.view=view;vm.runInContext('awLogicView=view;awDraw()',context);
 const svg=$('aw-views').children[0].children[0];
 const target=svg.children[1].children.find(n=>n.attrs['data-arch-key']===key);
 assert.ok(target,`missing logic target ${key}`);
 target.getBoundingClientRect=()=>({left:90,top:140,right:290,bottom:216,height:76});
 target.onclick({stopPropagation(){}});
 const pop=svg.children.at(-1);assert.equal(pop.tag,'foreignObject');
 assert.equal(pop.children[0].children[1].textContent,key);
 assert.ok(pop.attrs.x>=0 && pop.attrs.x+pop.attrs.width<=320,'logic popup left visible viewport');
}
vm.runInContext('awStatus="verified";awOnly=true;awDraw()',context);
assert.equal(walk($('aw-views')).filter(n=>n.attrs['data-arch-key']==='state' || n.attrs['data-arch-key']==='transition').length,0,'logic filters retained findings');

// A long guard on a first-column self-transition stays in the scrollable map
// and can be read in full by selecting either the arrow or its caption.
const retryGuard='Only retry after the payment provider confirms the original request has failed';
const retryID='logic:payment:transition:retry';
const taskSnapshot=context.snapshot;
context.snapshot={findings:{},areas:{},logic:{
 sources:{payment:'docs/flow.md'}, kinds:{[retryID]:'transition'}, labels:{[retryID]:'Pending → Pending · '+retryGuard},
 layouts:{payment:{width:600,height:364,nodes:[],edges:[{
  id:retryID,points:[[280,98],[310,98],[310,260],[120,260],[120,172]],label_at:[160,260],caption:retryGuard
 }]}}
}};
vm.runInContext('awSnapshot=snapshot;awLogicView="payment";awOnly=false;awStatus="";awDraw()',context);
const retrySVG=$('aw-views').children[0].children[0];
const retryDrawing=retrySVG.children[1];
const retryPill=retryDrawing.children.find(n=>n.attrs['data-arch-key']===retryID);
assert.ok(retryPill.children.find(c=>c.tag==="rect").attrs.x>=0,'guard starts outside the scrollable map');
assert.ok(retryPill.children.find(c=>c.tag==="rect").attrs.x+retryPill.children.find(c=>c.tag==="rect").attrs.width<=retrySVG.attrs.width,'guard extends beyond the canvas');
context.window.innerWidth=1200;
retryPill.getBoundingClientRect=()=>({left:8,top:310,right:652,bottom:336,height:26});
for (const target of [retryPill,retryDrawing.children.find(n=>n.tag==='polyline')]) {
 target.onclick({stopPropagation(){}});
 const retryPopup=retrySVG.children.at(-1);
 assert.equal(retryPopup.attrs.width,312,'transition popup should use the visible width when its anchor fills the viewport');
 assert.ok(walk(retryPopup).some(n=>n.textContent==='Pending → Pending · '+retryGuard),'transition popup is missing the full guard');
}
context.window.innerWidth=390;
context.snapshot=taskSnapshot;
vm.runInContext('awSnapshot=snapshot;awDraw()',context);
// Stale verification must visibly lose its green lifecycle presentation.
const staleFinding={title:'Retained verification',status:'verified',severity:'warning',source:'reviewer',evidence:'checks.log',stale:true,stale_reason:'Anchor removed or unresolved'};
context.staleFinding=staleFinding;
vm.runInContext('awOpen(testSVG,anchor,"checkout",[staleFinding])',context);
function descendants(node) {return [node,...node.children.flatMap(descendants)];}
const staleNodes=descendants(testSVG.children.at(-1));
assert.ok(staleNodes.some(n=>n.textContent==='stale · verified' && n.attrs['data-status']==='stale'));
assert.ok(staleNodes.some(n=>(n.textContent||'').includes('Anchor removed or unresolved')));

// ---- Viewport: zoom bar, wheel, keys, drag and pinch on every drawing.
context.snapshot=require('./architecture-fixture.cjs');
vm.runInContext('awMode="technical";awZoom={};awOnly=false;awSeverity="";awStatus="";awKind="";awSearch="";awSnapshot=snapshot;awDraw()',context);
const scroll=$('aw-views').children[0],view=scroll.children[0],bar=scroll.children[1];
assert.equal(view.attrs.viewBox,'0 0 820 320');assert.equal(view.attrs.width,820);
assert.equal(bar.className,'aw-zoombar');assert.equal(bar.attrs.role,'toolbar');
assert.deepEqual(bar.children.map(b=>b.attrs['aria-label']||b.className),['Zoom out (-)','aw-zoom-level','Zoom in (+)','Fit to view (0)','Actual size (1)']);
assert.equal(scroll.attrs.tabindex,'0');
const level=bar.children[1];assert.equal(level.textContent,'100%');
Object.assign(scroll,{clientWidth:400,clientHeight:300,scrollLeft:0,scrollTop:0,scrollWidth:820,scrollHeight:320});
bar.children[2].onclick();assert.equal(level.textContent,'125%');assert.equal(view.attrs.width,1025);assert.equal(view.attrs.height,400);
for(let i=0;i<20;i++)bar.children[2].onclick();assert.equal(level.textContent,'400%','zoom stops at 400%');
for(let i=0;i<20;i++)bar.children[0].onclick();assert.equal(level.textContent,'25%','zoom stops at 25%');
bar.children[4].onclick();assert.equal(level.textContent,'100%');
$('aw-views').clientWidth=410;bar.children[3].onclick();assert.equal(level.textContent,'50%','fit to the visible width');
bar.children[4].onclick();
// Ctrl or Cmd+wheel zooms about the cursor; plain wheel stays native; Shift+wheel scrolls sideways.
let stopped=false;scroll.scrollLeft=0;scroll.scrollTop=0;
scroll.listeners.wheel({ctrlKey:true,deltaY:-100,deltaMode:0,clientX:100,clientY:100,preventDefault(){stopped=true;}});
assert.ok(stopped);assert.equal(level.textContent,'165%');assert.equal(Math.round(scroll.scrollLeft),65,'the point under the cursor stays put');
bar.children[4].onclick();scroll.scrollLeft=0;
scroll.listeners.wheel({deltaY:40,deltaX:0,deltaMode:0,preventDefault(){throw Error('plain wheel must scroll natively');}});
stopped=false;scroll.listeners.wheel({shiftKey:true,deltaY:40,deltaX:0,deltaMode:0,preventDefault(){stopped=true;}});
assert.ok(stopped);assert.equal(scroll.scrollLeft,40);
// Keys on the focused drawing: arrows pan, + and - zoom, 0 fits, 1 is 100%.
const key=k=>{let done=false;scroll.listeners.keydown({key:k,target:scroll,preventDefault(){done=true;}});return done;};
scroll.scrollLeft=0;scroll.scrollTop=0;
assert.ok(key('ArrowRight'));assert.equal(scroll.scrollLeft,60);assert.ok(key('ArrowDown'));assert.equal(scroll.scrollTop,60);
assert.ok(key('+'));assert.equal(level.textContent,'125%');assert.ok(key('-'));assert.equal(level.textContent,'100%');
assert.ok(key('0'));assert.equal(level.textContent,'50%');assert.ok(key('1'));assert.equal(level.textContent,'100%');
assert.ok(!key('Enter'),'Enter is left to the focused element');
let typed=false;scroll.listeners.keydown({key:'0',target:{tagName:'TEXTAREA'},preventDefault(){typed=true;}});assert.ok(!typed,'typing in the popover must not zoom');
// Drag pans; the click that ends a drag selects nothing.
scroll.scrollLeft=100;scroll.scrollTop=100;
scroll.listeners.pointerdown({pointerId:1,pointerType:'mouse',button:0,clientX:100,clientY:100,target:view});
scroll.listeners.pointermove({pointerId:1,pointerType:'mouse',clientX:102,clientY:101});assert.equal(scroll.scrollLeft,100,'a small move is still a click');
scroll.listeners.pointermove({pointerId:1,pointerType:'mouse',clientX:60,clientY:70});
assert.equal(scroll.scrollLeft,140);assert.equal(scroll.scrollTop,130);assert.ok(scroll.attrs.class.includes('aw-panning'));
scroll.listeners.pointerup({pointerId:1});assert.ok(!scroll.attrs.class.includes('aw-panning'));
let swallowed=false;scroll.listeners.click({stopPropagation(){swallowed=true;},preventDefault(){}});assert.ok(swallowed);
setTimeout(()=>{
 // Two fingers pinch-zoom.
 scroll.listeners.pointerdown({pointerId:2,pointerType:'touch',clientX:100,clientY:100,target:view});
 scroll.listeners.pointerdown({pointerId:3,pointerType:'touch',clientX:140,clientY:100,target:view});
 scroll.listeners.pointermove({pointerId:3,pointerType:'touch',clientX:180,clientY:100});
 assert.equal(level.textContent,'200%');
 scroll.listeners.pointerup({pointerId:2});scroll.listeners.pointerup({pointerId:3});
 // Zoom is kept across a redraw, and the popover keeps its natural size when zoomed.
 vm.runInContext('awDraw()',context);
 const again=$('aw-views').children[0];assert.equal(again.children[1].children[1].textContent,'200%');assert.equal(again.children[0].attrs.width,1640);
 const zoomed=again.children[0],node=walk(zoomed).find(n=>n.attrs['data-arch-key']==='services');
 node.getBoundingClientRect=()=>({left:40,top:40,right:240,bottom:130,height:90});
 context.window.innerWidth=1200;
 node.onclick({stopPropagation(){}});
 const pop=zoomed.children.at(-1),box=pop.children[0];
 assert.equal(pop.tag,'foreignObject');assert.equal(box.style.transform,'scale(0.5)');assert.equal(box.style.width,pop.attrs.width*2+'px');
}, 1);

// ---- A compiled architecture labels what Marshal extracted and what a model stated.
// It runs after the viewport checks above, which redraw on a timer.
setTimeout(()=>{
context.snapshot={title:'shop',notice:'',layouts:{},findings:{},areas:{},members:{},
 parts:{web:{kind:'component',purpose:'Serve pages',files:['web/'],compiled:true,source_files:3},store:{kind:'component',purpose:'Keep orders',files:['store/'],compiled:true,source_files:2},mail:{kind:'component',purpose:'Send receipts',files:['mail/'],compiled:true}},
 connections:{'web--store':{from:'web',to:'store',origin:'extracted',imports:'SaveOrder, Order'},'store--mail':{from:'store',to:'mail',origin:'stated',stated:true,carries:'receipt requests',protocol:'queue'},'web--mail':{from:'web',to:'mail',origin:'planned'}}};
const labelled=id=>Object.fromEntries(vm.runInContext('awSnapshot=snapshot;awDetails('+JSON.stringify(id)+',false)',context));
assert.deepEqual({...labelled('web--store')},{'Kind':'connection','From':'web','To':'store','Extracted from code':'imports SaveOrder, Order'});
assert.deepEqual({...labelled('store--mail')},{'Kind':'connection','From':'store','To':'mail','Stated by a model':'receipt requests · queue'});
assert.deepEqual({...labelled('web--mail')},{'Kind':'connection','From':'web','To':'mail','Planned':'stated as planned; the code does not have this use yet'});
assert.deepEqual({...labelled('web')},{'Kind':'component','Purpose · stated by a model':'Serve pages','Depends on · extracted from code':'store','Used by':'none','Planned uses':'mail','Source files · extracted from code':'3','Files':'web/'});
assert.deepEqual({...labelled('store')},{'Kind':'component','Purpose · stated by a model':'Keep orders','Depends on · extracted from code':'none','Used by':'web','Connects to · stated by a model':'mail','Source files · extracted from code':'2','Files':'store/'});
}, 20);

async function testWorkspaceFreshness() {
 const nodes = new Map(), requests = [];
 const node = id => {
  if (!nodes.has(id)) nodes.set(id, new Element(id === 'aw-revision' ? 'select' : 'div'));
  return nodes.get(id);
 };
 const board = vm.createContext({
  consoleStatus: undefined, consoleFirst: undefined, commandPreview: null,
  disposeConsoleAuto(){},
  disposeConsoleRuns(){},
  $: node, dismissCommandFailure(){}, document: {...document, querySelectorAll: () => []},
  location: {hash:''}, window: {addEventListener(){}}, setTimeout, clearTimeout,
  frame: {top:{run:''}, plan:{accepted:'', stages:[]}, requests:[]},
  render: f => board.renderArchitecture(f), pending:false, cap: text => text, kv(_out, name, value) { if (name === "Revision") board.displayedRevision = value; }, feedback(){}, refresh: () => Promise.resolve(),
  auth: () => ({Authorization:'Bearer test'}),
  boardFetch: (path, options) => new Promise((resolve, reject) => requests.push({path, options, resolve, reject})),
  commandPanel: () => node('architecture-confirm'),
  settingReceiptTimer: null, settingStorage: 'saved-request', settingSubmitted: 'saved-request-submitted', submittedComposer: null, sessionStorage: {
   getItem: key => key === 'saved-request' ? JSON.stringify(board.savedRequest) : null, setItem(){}, removeItem(){}
  }
 });
 for (const [start,end] of [
  ['  function el(', '  function toneClass('],
  ['  var sigs', '  // ---- the frame'],
  ['  // ---- Accepted architecture workspace', '  // ---- Team ---'],
  ['  function teamCapabilities(', '  // Team actions:'],
  ['  function savedSetting(', '  function commandQuestion('],
  ['  function evGet(', '  function evStatus(']
 ]) vm.runInContext(source.slice(source.indexOf(start), source.indexOf(end)), board);

 const picker = node('aw-revision'), notice = node('aw-notice');
 const navigate = hash => { board.location.hash = hash; board.applyRoute(false); };
 const render = () => board.renderArchitecture(board.frame);
 const receive = (op, status) => {
  board.savedRequest = {requestId:'change', op, target:{kind:op.startsWith('team/') ? 'team' : 'architecture-element'}};
  return board.showSettingReceipt(board.savedRequest, {requestId:'change', status, result:'Done', revision:2});
 };
 const take = (path = '/api/architecture') => {
  assert.equal(requests.length, 1, `expected one request to ${path}`);
  const request = requests.shift();
  assert.equal(request.path, path);
  assert.equal(request.options.headers.Authorization, 'Bearer test');
  return request;
 };
 const settle = () => new Promise(resolve => setImmediate(resolve));
 const finish = async (request, status, data) => {
  request.resolve({status, ok:status === 200, json: () => data === undefined ? Promise.reject(new Error('not JSON')) : Promise.resolve(data)});
  await settle();
 };
 const history = [{kind:'NOW', revision:1}, {kind:'THEN', revision:2}];
 const snapshot = (text, readOnly = false) => ({notice:text, layouts:{}, history, read_only:readOnly});
 const accepted = {op:'team/architecture.open', target:{kind:'team', id:'architecture'}, revision:1, attemptId:'accepted-1'};

 render();
 assert.equal(requests.length, 0, 'the first Home frame must not read Architecture');
 navigate('#architecture');
 await finish(take(), 204);
 assert.equal(notice.textContent, 'No project-wide architecture contract has been accepted yet.');
 navigate('#home');
 board.frame.settingsActions = {capabilities:[accepted]};
 render();
 assert.equal(requests.length, 0, 'a frame change while on Home must not read Architecture');
 navigate('#architecture');
 await finish(take(), 200, snapshot('Accepted revision 1'));
 assert.equal(notice.textContent, 'Accepted revision 1');
 assert.deepEqual(picker.children.map(n => n.value), ['', 'NOW:1', 'THEN:2']);
 navigate('#home');
 navigate('#architecture');
 await finish(take(), 204);
 assert.doesNotMatch(notice.textContent, /has been accepted yet/);

 board.frame.plan.done = 5;
 accepted.token = 'new token';
 board.frame.decision = {kind:'ask'};
 render();
 assert.equal(requests.length, 0, 'unrelated frame changes must not read Architecture');

 accepted.revision = 2;
 render();
 const old = take();
 board.frame.plan.accepted = 'accepted rev 99';
 render();
 assert.equal(requests.length, 0, 'plan approval does not change the accepted architecture');
 accepted.revision = 3;
 render();
 await finish(take(), 200, snapshot('Accepted revision 3'));
 await finish(old, 200, snapshot('Old revision'));
 assert.equal(notice.textContent, 'Accepted revision 3');

 board.frame.plan.stages = [{name:'arch', note:'rev 2', state:'done'}];
 board.frame.plan.accepted = 'Accepted rev 99';
 board.frame.architecture = { revision: 4, accepted: true };
 render();
 await finish(take(), 204);
 assert.equal(board.displayedRevision, 'revision 4');
 // With an accepted revision and no diagram the notice is one line, not
 // empty: it points to the accepted map's button above.
 assert.equal(notice.textContent, 'Use Show the accepted architecture map above to view the accepted revision.');

 board.frame.decision = {kind:'architecture', revision:'draft:5', nodes:[], lines:[]};
 board.frame.architecture = { revision: 5, accepted: false };
 render();
 assert.equal(requests.length, 0, 'a proposal does not change the accepted workspace');
 accepted.revision = 4;
 render();
 const beforeHistory = take();
 picker.value = 'THEN:2';
 picker.onchange();
 const historyPath = '/api/architecture?kind=THEN&revision=2';
 await finish(take(historyPath), 200, snapshot('Selected revision', true));
 await finish(beforeHistory, 503);
 assert.equal(notice.textContent, 'Selected revision');
 assert.equal(picker.value, 'THEN:2');
 assert.equal(board.awSnapshot.read_only, true);
 assert.equal(node('aw-revision-offer').hidden, true);

 delete board.frame.decision;
 board.frame.architecture.accepted = true;
 render();
 assert.equal(requests.length, 0, 'settling the card does not change selected history');
 for (const op of ['architecture/note.add', 'architecture/finding.status', 'team/architecture.sync']) {
  await receive(op, 'applied');
  await finish(take(historyPath), 200, snapshot('Selected revision', true));
  assert.equal(picker.value, 'THEN:2');
 }
 await receive('architecture/note.add', 'refused');
 await receive('team/provider.verify', 'applied');
 assert.equal(requests.length, 0, 'other receipts must not read Architecture');

 picker.value = '';
 picker.onchange();
 await finish(take(), 401);
 assert.equal(notice.textContent, 'This Board session expired. Open a new Board link.');
 node('aw-load').onclick();
 await finish(take(), 503);
 assert.equal(notice.textContent, 'Could not load the architecture.');
 node('aw-load').onclick();
 await finish(take(), 200);
 assert.equal(notice.textContent, 'Could not load the architecture.', 'invalid response was treated as a diagram');
 node('aw-load').onclick();
 take().reject(new Error('network'));
 await settle();
 assert.equal(notice.textContent, 'Could not load the architecture.');
}
testWorkspaceFreshness().catch(error => { console.error(error); process.exitCode = 1; });

// An accepted revision whose diagram is missing is not called "none accepted".
// It runs after the timed checks above.
process.once('beforeExit',()=>(async()=>{
 const settle=()=>new Promise(resolve=>setImmediate(resolve));
 context.evGet=()=>Promise.resolve({ok:true,code:204,d:{}});
 for (const [accepted,map,words] of [
  [true,false,'The accepted revision is named below. Its diagram cannot be shown right now.'],
  [true,true,'Use Show the accepted architecture map above to view the accepted revision.'],
  [false,false,'No project-wide architecture contract has been accepted yet.']]) {
  $('aw-revision').value='';context.accepted=accepted;context.map=map;
  vm.runInContext('awHasAccepted=accepted;awAcceptedMap=map;awLoad()',context);
  assert.equal($('aw-notice').textContent,'Reading architecture…');
  await settle();
  assert.equal($('aw-notice').textContent,words);
  assert.equal($('aw-toolbar').hidden,true,'a toolbar without a diagram');
 }
})().catch(err=>{console.error(err);process.exit(1);}));
