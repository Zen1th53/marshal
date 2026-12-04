const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
class Element {
 constructor(tag) { this.tag=tag; this.children=[];this.attrs={};this.value='';this.checked=false;this.scrollHeight=150;this.style={setProperty(){}}; }
 appendChild(n) {n.parentNode=this;n.ownerSVGElement=this.tag==='svg'?this:this.ownerSVGElement;this.children.push(n);return n;}
 addEventListener(k,f) {this.listeners=this.listeners||{};this.listeners[k]=f;}
 setAttribute(k,v) {this.attrs[k]=v;}
 getBoundingClientRect() {return {left:0,top:0,right:320,bottom:500,width:320,height:500};}
 replaceChildren() {this.children=[];}
 remove() {this.removed=true;}
 focus() {this.focused=true;}
 contains(n) {return n===this || this.children.some(c=>c.contains(n));}
}
const nodes=new Map(), events={};const $=id=>{if(!nodes.has(id))nodes.set(id,new Element('div'));return nodes.get(id);};
const document={createElement:tag=>new Element(tag),createElementNS:(_,tag)=>new Element(tag),addEventListener:(k,f)=>events[k]=f};
const source=fs.readFileSync('page/app.js','utf8');
const context=vm.createContext({document,$,Set,window:{innerWidth:320,innerHeight:500,addEventListener(){}},evGet:()=>Promise.resolve({ok:true,d:{}})});
vm.runInContext(source.slice(source.indexOf('  // ---- Accepted architecture workspace'),source.indexOf('  // ---- Architecture ---')),context);
context.snapshot={notice:'HEAD',layouts:{architecture:{width:1200,height:700,nodes:[{id:'api',x:10,y:10,width:200,height:100}],edges:[]}}, findings:{api:[{title:'<script>unsafe</script>',severity:'error',source:'conformance',status:'open',evidence:'api.go:3'}]},areas:{}};
vm.runInContext('awSnapshot=snapshot;awDraw()',context);
const svg=$('aw-views').children[0].children[0];assert.equal(svg.attrs.width,1200,'natural size shrank');
const group=svg.children[1].children[0];assert.equal(group.attrs.tabindex,0);
group.onkeydown({key:'Enter',preventDefault(){},stopPropagation(){}});
assert.equal(svg.children.at(-1).tag,'foreignObject');
const popup=svg.children.at(-1);assert.ok(popup.attrs.x>=0);assert.ok(popup.attrs.x+popup.attrs.width<=320,'popover not clamped');
assert.equal(popup.children[0].children[2].children[0].children[0].textContent,'<script>unsafe</script>');
events.keydown({key:'Escape'});assert.equal(popup.removed,true);
group.onclick({stopPropagation(){}});events.click({target:new Element('div')});assert.equal(svg.children.at(-1).removed,true);
vm.runInContext('awSeverity="warning"',context);vm.runInContext('awDraw()',context);let current=$('aw-views').children[0].children[0].children[1].children[0];assert.equal(current.children.length,5,'severity count retained');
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
assert.equal(charge.children[0].attrs.class,'aw-edge-pill');
assert.equal(charge.children[0].attrs.x+charge.children[0].attrs.width/2,270);
assert.ok(charge.children[0].attrs.x>=230);
assert.ok(charge.children[0].attrs.x+charge.children[0].attrs.width<=310);
assert.ok(charge.children[charge.children.length-1].children[0].attrs.cy-11>=charge.children[0].attrs.y+charge.children[0].attrs.height);
context.snapshot.layouts.architecture.edges=[{id:'routed',points:[[330,130],[350,130],[350,230]],label_at:[340,130],caption:'route'}];
vm.runInContext('awDraw()',context);
const routed=$('aw-views').children[0].children[0].children[1].children.find(c=>c.attrs['aria-label']==='route: 0 findings');
assert.equal(routed.children[0].attrs.x+routed.children[0].attrs.width/2,350);
assert.equal(routed.children[0].attrs.y+13,180);

// A clean area still receives a plane, and findings use circular severity markers.
context.snapshot.areas={};
vm.runInContext('awSnapshot=snapshot;awDraw()',context);
const overview=$('aw-views').children[0].children[0];
const cleanArea=overview.children[1].children.find(c=>c.attrs['aria-label']==='experience: 0 findings');
assert.ok(cleanArea.attrs.class.includes('aw-zone'),'area styling must use membership, not findings');
assert.equal(cleanArea.children[0].attrs.class,'aw-plane');
assert.equal(cleanArea.children[1].attrs.class,'aw-tag');
const checkout=$('aw-views').children[1].children[0].children[1].children.find(c=>c.attrs['aria-label']==='checkout: 1 findings');
const marker=checkout.children.at(-1);
assert.ok(marker.attrs.class.includes('aw-error'));
assert.equal(marker.children[0].tag,'circle');
assert.equal(marker.children[1].textContent,'!');
assert.equal(marker.children[3].textContent,1);
checkout.onclick({stopPropagation(){}});
const card=$('aw-views').children[1].children[0].children.at(-1).children[0].children[2].children[0];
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
$("aw-status-verified").onclick();assert.equal(vm.runInContext("awStatus",context),"verified");assert.equal($("aw-status-open").attrs["aria-pressed"],"false");
$("aw-status-all").onclick();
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
assert.ok(retryPill.children[0].attrs.x>=0,'guard starts outside the scrollable map');
assert.ok(retryPill.children[0].attrs.x+retryPill.children[0].attrs.width<=retrySVG.attrs.width,'guard extends beyond the canvas');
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
