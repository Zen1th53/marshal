// A small DOM double exercises the shipped script, including click handlers.
// Keep this independent of browser downloads so local Go tests can run it.
const fs=require('node:fs'),vm=require('node:vm'),assert=require('node:assert/strict');
class Element {
  constructor(tag='div'){this.tagName=tag;this.localName=tag;this.children=[];this.attributes={};this.dataset={};this.style={};this.hidden=false;this.value='';this.textContent='';this.className='';this.options=[{},{},{}];this.classList={remove:name=>{this.className=this.className.split(' ').filter(n=>n!==name).join(' ');},toggle:(name,on)=>{const names=new Set(this.className.split(' '));if(on)names.add(name);else names.delete(name);this.className=[...names].join(' ');}};}
  contains(item){return this===item||this.children.some(child=>child.contains?.(item));}
  get firstChild(){return this.children[0];}
  querySelectorAll(selector){const out=[],walk=n=>{for(const c of n.children||[]){if(c&&typeof c==='object'&&matchesSelector(c,selector))out.push(c);walk(c);}};walk(this);return out;}
  get firstElementChild(){return this.firstChild;}
  getAttribute(k){return this.attributes[k];}
  toggleAttribute(k,on){if(on)this.attributes[k]='';else delete this.attributes[k];}
  setAttribute(k,v){this.attributes[k]=String(v);if(k==='class')this.className=v;if(k.startsWith('data-'))this.dataset[k.slice(5)]=v;}
  append(...items){for(const item of items)Object.defineProperty(item,'parentNode',{value:this,writable:true,configurable:true});this.children.push(...items);} replaceChildren(...items){this.children=[];this.append(...items);} focus(){} click(){this.onclick?.();} remove(){if(this.parentNode)this.parentNode.children=this.parentNode.children.filter(n=>n!==this);} querySelector(){return null;} getComputedTextLength(){return 0;}
}
// Enough of CSS selectors for the page: [attr], [attr=value], .class and tag, comma-separated.
function matchesSelector(n,selector){return selector.split(',').some(one=>{one=one.trim();const m=/^\[([\w-]+)(?:=["']?([^"'\]]*)["']?)?\]$/.exec(one);if(m){const v=m[1].startsWith('data-')?n.dataset?.[m[1].slice(5)]:n.attributes?.[m[1]];return m[2]===undefined?v!==undefined&&v!=='':String(v)===m[2];}if(one.startsWith('.'))return String(n.className||'').split(' ').includes(one.slice(1));return n.tagName===one;});}
const elements=new Map(),get=id=>{if(!elements.has(id))elements.set(id,new Element());return elements.get(id);};
const document={getElementById:get,createElement:tag=>new Element(tag),createElementNS:(_,tag)=>new Element(tag),createTextNode:text=>({textContent:text}),documentElement:{},body:new Element(),querySelector:selector=>get(selector),querySelectorAll:()=>[]};
const page=fs.readFileSync(process.argv[2],'utf8'),fixture=JSON.parse(fs.readFileSync(process.argv[3],'utf8'));
const pageContext=(document,search)=>vm.createContext({document,URLSearchParams,setTimeout,location:{search},history:{replaceState(){}},CSS:{escape:x=>x},confirm:()=>true,fetch:()=>{throw Error('Unexpected network call');}});
const settle=()=>new Promise(resolve=>setImmediate(resolve));
async function checkLateHistory(run,get,context){
 const previousFetch=context.fetch;
 const snapshot=JSON.parse(JSON.stringify(run('state')));
 Object.assign(snapshot,{revision:2,read_only:true});
 delete snapshot.history;
 run("fetchedHistory.push({revision:2});draw()");
 let finish;
 context.fetch=(url,opt)=>{
  if(url!=='/api/history?revision=2')return previousFetch(url,opt);
  return new Promise(resolve=>{finish=()=>resolve({ok:true,json:async()=>snapshot});});
 };
 const button=get('history-list').children.find(li=>li.children[0].textContent==='rev 2').children[0];
 assert.equal(button.disabled,false);
 button.onclick();
 get('history-live').onclick();
 finish();
 await settle();
 assert.equal(run('selectedHistory'),null);
 assert.equal(get('revision-bar').textContent,'rev 3 → 4 · proposed');
 assert.equal(get('approve').disabled,false,'a late history response must leave Accept enabled');
 context.fetch=previousFetch;
}
const context=pageContext(document,'?layout=classic');
let script=page.split('<script>')[1].split('</script>')[0].replace('__REVIEW_TOKEN__',"'fixture-token'");
script=script.slice(0,script.indexOf('Promise.allSettled([loadBuilders()'));
vm.runInContext(script,context);context.fixture=fixture;
const run=code=>vm.runInContext(code,context);
run('state=fixture;draw()');
// Generic columns include disconnected parts below their connected neighbours.
// This is the eight-part, three-column shape that used to overflow its bands.
{
const nodes=[
  ['cli',72,72,150],['marshal-config',72,200,200],['module',72,328,200],['project-docs',72,456,200],
  ['planner',352,72,180],['runner',352,200,180],['store',612,72,180],['provider',612,200,180]
].map(([id,x,y,width])=>({id,x,y,width,height:72}));
const edges=[
  {id:'plan',points:[[222,108],[352,108]]},
  {id:'save',points:[[532,108],[612,108]]},
  {id:'run',points:[[532,236],[612,236]]}
];
context.columnLayout={version:'generic-v3',width:864,height:600,nodes,edges};
const before=JSON.stringify(context.columnLayout);
const checkBands=()=>{
  const groups=run('bands(columnLayout)');
  assert.equal(groups.length,new Set(context.columnLayout.nodes.map(n=>n.x)).size);
  for(const n of context.columnLayout.nodes){
    const containing=groups.filter(g=>{
      const r=g.children[0].attributes;
      return +r.x<=n.x&&+r.y<=n.y&&+r.x+ +r.width>=n.x+n.width&&+r.y+ +r.height>=n.y+n.height;
    });
    assert.equal(containing.length,1,`${n.id} must be inside its column band`);
  }
};
checkBands();
assert.equal(JSON.stringify(context.columnLayout),before,'bands must preserve node spacing and edge geometry');
// A column without any connections, including a single-column drawing, still has a band.
context.columnLayout={...context.columnLayout,edges:[]};checkBands();
context.columnLayout={...context.columnLayout,nodes:nodes.slice(0,4)};checkBands();
}
assert.equal(get('revision-bar').textContent,'rev 3 → 4 · proposed');
const diagram=()=>get('diagram').children,part=id=>diagram().find(n=>n.dataset.id===id);
for(const [id,status] of [['current','existing'],['added','new'],['edited','changed'],['removed','removed'],['existing-edge','existing'],['new-edge','new'],['changed-edge','changed'],['removed-edge','removed'],['implicit-edge','new']])assert.ok(part(id).className.split(' ').includes(status),id);
assert.ok(part('edited').children.some(n=>n.className==='change-outline'));
assert.ok(part('added').children.some(n=>n.textContent==='built'));
assert.ok(part('edited').children.some(n=>n.textContent==='differs from the architecture'));
// Focus: a part and its direct neighbours stay bright; the panel lists links.
run("openPart('current')");
assert.ok(get('diagram').className.split(' ').includes('focusing'));
assert.ok(part('current').className.split(' ').includes('lit'));assert.ok(part('edited').className.split(' ').includes('lit'));
assert.ok(!part('untouched').className.split(' ').includes('lit'));
assert.ok(get('incoming').children.length>=3);assert.ok(get('outgoing').children.length>=2);
run('closeEditor()');assert.ok(!get('diagram').className.split(' ').includes('focusing'));
// Advanced view routing: a part without sub-parts opens a derived code level
// only in Advanced view; unknown or stale segments fall back to the top.
assert.equal(run("hashFor(['a','~x/y'])"),'#/a/~x%2Fy');
assert.equal(run("advanced=false;path=['added'];draw();path.length"),0);assert.equal(run('view'),'architecture');
assert.equal(run("advanced=true;path=['added'];draw();view"),'code:added');
assert.equal(get('crumbs').hidden,false);assert.ok(run("shown()!==base()&&shown().layouts['code:added']!==undefined"));
assert.equal(run("path=['nope'];draw();path.length"),0);
assert.equal(run("path=['added','~a','~b'];draw();path.join('/')"),'added/~a');
assert.equal(run("advanced=false;path=[];derivedView=null;draw();view"),'architecture');assert.equal(get('crumbs').hidden,true);
// Search highlights matching parts across drawings.
get('search').value='changed';get('search').oninput();assert.ok(part('edited').className.split(' ').includes('match'));
get('search').value='';get('search').oninput();assert.ok(!part('edited').className.split(' ').includes('match'));
run("openElement('component','edited')");
assert.ok(get('change-detail').children[0].children.some(row=>row.children.some(n=>n.textContent==='Before')));
assert.ok(get('change-detail').children[0].children.some(row=>row.children.some(n=>n.textContent==='After')));
run("openElement('connection','changed-edge')");
assert.ok(get('change-detail').children[0].children.some(row=>row.children.some(n=>n.textContent==='Before traffic')));
get('only-changes').checked=true;get('only-changes').onchange();
assert.ok(part('current'));assert.equal(part('untouched'),undefined);assert.ok(part('added'));
// Selecting an archived drawing never replaces the live proposal used by POSTs.
run(`state.history=[{...JSON.parse(JSON.stringify(fixture)),revision:3,base_revision:2,approved:true,date:'2026-11-19',goal:'Goal A',run:'Run A',accepted_by:'Owner'}];renderHistory()`);
assert.ok(get('history-list').children[0].children[0].children[0].textContent.includes('Accepted by: Owner'));
get('history-list').children[0].children[0].onclick();
assert.equal(get('revision-bar').textContent,'rev 3 · current');assert.equal(get('approve').disabled,true);assert.equal(run('state.revision'),4);
run("openElement('component','edited')");assert.equal(get('submit').hidden,true);
get('history-live').onclick();assert.equal(get('revision-bar').textContent,'rev 3 → 4 · proposed');
run('state.approved=true;state.revision=9;draw()');assert.equal(get('revision-bar').textContent,'rev 4 · current');
run('state.revision=4;state.architecture.base_revision=state.base_revision;delete state.base_revision;draw()');assert.equal(get('revision-bar').textContent,'rev 4 · current');
run('delete state.architecture.base_revision');
// An older seed has no changes, history, conformance or baseline metadata.
run(`delete state.base_revision;delete state.history;for(const list of [state.architecture.components,state.architecture.connections])for(const item of list){delete item.change;delete item.conformance;}state.approved=false;draw()`);
assert.equal(part('added'),undefined); // all parts are untouched while filtered
get('only-changes').checked=false;get('only-changes').onchange();
assert.ok(part('added').className.includes('existing'));assert.ok(part('implicit-edge').className.includes('existing'));
// A proposed revision waiting for Accept is listed; "none recorded" is never said beside it.
assert.equal(get('history-list').children[0].children[0].textContent,'rev '+run('contractRevisions().revision')+' · proposed, waiting for your Accept');
assert.ok(!get('history-list').children.some(li=>li.textContent==='No revisions recorded yet.'));
run('state.approved=true;draw()');
assert.equal(get('history-list').children[0].textContent,'No revisions recorded yet.');
run('state.approved=false;draw()');
// A supplied previous snapshot also supplies before fields when the item has no inline copy.
run(`state.base_revision=3;state.architecture.components.find(c=>c.id==='edited').change='changed';delete state.architecture.components.find(c=>c.id==='edited').before;state.history=[{revision:3,architecture:{components:[{id:'edited',responsibility:'Previous snapshot'}]}}];openElement('component','edited')`);
assert.ok(get('change-detail').children[0].children.some(row=>row.children.some(n=>n.textContent==='Previous snapshot')));
// Containers stay visible when a changed child belongs to a nested diagram.
run(`state.architecture.components.find(c=>c.id==='edited').parent='untouched';$('only-changes').checked=true;draw()`);
assert.ok(part('untouched'));

// The runtime's own seed: the contract revision is source_contract.revision
// (state.revision counts review updates), and history and build status come
// from /api/history and /api/conformance.
(async()=>{
run(`state.architecture.components.find(c=>c.id==='edited').parent=undefined;delete state.history;state.approved=false;state.revision=17;state.base_revision=3;state.architecture.source_contract={id:'project',revision:4,digest:'d'};$('only-changes').checked=false;draw()`);
assert.equal(get('revision-bar').textContent,'rev 3 → 4 · proposed');
// Click to open: one click on a part with sub-parts opens it (breadcrumb and
// #path follow) and shows that part's panel inside; a leaf click focuses; a pan
// drag that starts on a part never opens it; Back returns to the top.
const tick=()=>new Promise(r=>setTimeout(r,0)),pushed=[];context.setTimeout=setTimeout;context.history.pushState=(_s,_t,url)=>pushed.push(url);
run(`state.architecture.components.push({id:'inner',name:'Inner part',parent:'untouched',responsibility:'Inside'});state.layouts['sub:untouched']={version:'sub-v',width:400,height:200,nodes:[{id:'inner',x:20,y:20,width:200,height:80}],edges:[]};advanced=false;path=[];draw()`);
assert.ok(part('untouched').className.split(' ').includes('drillable'));assert.ok(!part('current').className.split(' ').includes('drillable'));
part('untouched').onpointerenter({clientX:1,clientY:1});assert.ok(get('tip').children.some(n=>String(n.textContent).includes('Click to open')));
const d=get('diagram'),onPart={closest:()=>null};
d.onpointerdown({pointerId:7,pointerType:'mouse',button:0,clientX:100,clientY:100,target:onPart});d.onpointermove({pointerId:7,clientX:150,clientY:110});d.onpointerup({pointerId:7});
part('untouched').onclick({detail:1});await tick();await tick();
assert.equal(run('path.length'),0,'a pan drag must not open the part');
part('current').onclick({detail:1});await tick();
assert.equal(run('path.length'),0);assert.ok(get('diagram').className.split(' ').includes('focusing'));assert.equal(run('target.id'),'current');
run('closeEditor()');
part('untouched').onclick({detail:1});await tick();await tick();
assert.equal(run("path.join('/')"),'untouched');assert.equal(run('view'),'sub:untouched');assert.equal(pushed.at(-1),'#/untouched');
assert.equal(get('crumbs').hidden,false);assert.ok(part('inner'));
assert.equal(get('editor').hidden,false);assert.equal(get('target-title').textContent,'Unconnected part');
assert.equal(run('target.diagram_id'),'architecture');assert.equal(get('open-sub').hidden,true);
context.location={hash:'#/'};context.onpopstate();await tick();await tick();
assert.equal(run('path.length'),0);assert.equal(get('crumbs').hidden,true);assert.ok(part('untouched'));
// Keyboard: Enter opens a part with an inside, Space only focuses it.
part('untouched').onkeydown({key:' ',target:part('untouched'),preventDefault(){}});await tick();assert.equal(run('path.length'),0);assert.equal(run('target.id'),'untouched');
part('untouched').onkeydown({key:'Enter',target:part('untouched'),preventDefault(){}});await tick();await tick();assert.equal(run("path.join('/')"),'untouched');
run(`closeEditor();path=[];delete state.layouts['sub:untouched'];state.architecture.components=state.architecture.components.filter(c=>c.id!=='inner');draw()`);
// Derived levels: Shift-click marks a file, the request names its path and
// binds to the enclosing reviewed part; area selection marks several files.
{
const code={kind:'files',dir:'pkg',part:'added',architecture:{components:[{id:'file-1',name:'a.go',responsibility:'File pkg/a.go',files:['pkg/a.go']},{id:'file-2',name:'b.go',responsibility:'File pkg/b.go',files:['pkg/b.go']}],connections:[{id:'use-1',source:'file-1',target:'file-2',label:'uses X',protocol:''}]},layout:{version:'derived-v1',width:600,height:200,nodes:[{id:'file-1',x:20,y:20,width:160,height:72},{id:'file-2',x:300,y:20,width:160,height:72}],edges:[{id:'use-1',source:'file-1',target:'file-2',points:[[180,56],[300,56]]}]}};
context.code=code;run(`advanced=true;path=['added'];derivedView={key:'code:added',data:code,snapshot:codeSnapshot('code:added',code)};draw()`);
assert.equal(run('view'),'code:added');assert.equal(get('area').disabled,false);
part('file-1').onclick({detail:1,shiftKey:true});
assert.equal(get('editor').hidden,false);assert.equal(get('decl-row').hidden,false);assert.ok(get('selection-meta').textContent.includes('a.go'));
const posts=[];context.fetch=async(url,opt)=>{const body=JSON.parse(opt.body);posts.push(body);const next=JSON.parse(JSON.stringify(run('state')));next.comments.push({id:'c'+posts.length,target:body.target,...(body.derived?{derived:{part:'added',elements:body.derived.items.map(i=>({kind:i.to?'connection':'file',...i})),breadcrumb:['added','pkg','a.go'],note:'derived from code, not reviewed'}}:{}),request_type:body.request_type,comment:body.comment,status:'queued',resolved:false});return {ok:true,json:async()=>next};};
get('request-type').value='comment';get('request-text').value='Why does a.go use b.go?';get('decl-name').value='Serve';await get('submit').onclick();
const sent=posts.at(-1);
assert.deepEqual(sent.derived,{part:'added',items:[{path:'pkg/a.go'}],name:'Serve'});
assert.equal(sent.target.kind,'component');assert.equal(sent.target.id,'added');assert.equal(sent.target.diagram_id,'architecture');
assert.ok(part('file-1').children.some(n=>n.className==='feedback-dot'),'open derived request shows a dot on the file');
assert.ok(!part('file-2').children.some(n=>n.className==='feedback-dot'));
assert.ok(run("acceptBlocker()!==t('accept_wait_reply')&&acceptBlocker()!==t('accept_open_request')"),'an open derived request never blocks Accept');
run('closeEditor()');run(`state.comments=state.comments.map(c=>({...c,status:'answered',resolved:true}));target={kind:'area',diagram_id:view,layout_version:'derived-v1',rect:{x:0,y:0,width:600,height:200},component_ids:['file-1','file-2'],connection_ids:['use-1']};openEditor()`);
get('request-type').value='comment';get('request-text').value='Explain these files';await get('submit').onclick();
assert.deepEqual(posts.at(-1).derived,{part:'added',items:[{path:'pkg/a.go'},{path:'pkg/b.go'},{path:'pkg/a.go',to:'pkg/b.go'}]});
run('renderHistory()');assert.ok(JSON.stringify(get('history-list').children.at(-1).children).includes('pkg/a.go'));
// A reviewed part opened into its derived level keeps a reviewed panel: no
// derived fields, the builder picker allowed, and a plain request on the part.
run(`closeEditor();state.comments=[];path=[];derivedView=null;draw()`);
const prevFetch=context.fetch;context.fetch=async(url,opt)=>String(url).startsWith('/api/codeview')?{ok:true,json:async()=>({...code,part:'current'})}:prevFetch(url,opt);
part('current').onclick({detail:1});for(let i=0;i<6;i++)await tick();
assert.equal(run('view'),'code:current');assert.equal(get('editor').hidden,false);assert.equal(run('target.id'),'current');assert.equal(run('target.diagram_id'),'architecture');
assert.equal(get('decl-row').hidden,true);assert.ok(!get('selection-meta').textContent.includes('Derived'));
get('request-type').value='comment';get('request-text').value='Is this part still needed?';await get('submit').onclick();
assert.equal(posts.at(-1).derived,undefined);assert.equal(posts.at(-1).target.id,'current');assert.equal(posts.at(-1).target.diagram_id,'architecture');
context.fetch=prevFetch;
run(`closeEditor();state.comments=[];advanced=false;path=[];derivedView=null;draw()`);
}
// The part panel names the contract revision too, never the review-state counter.
run("target={kind:'component',id:'edited'};openEditor()");assert.equal(get('selection-meta').textContent,'Revision 4 · edited');run('closeEditor()');
// The whole connection carries its full label as a tooltip; the caption may be cut.
assert.ok(part('existing-edge').children.some(n=>n.tagName==='title'&&n.textContent==='Current traffic'));
run(`Object.assign(object('connection','existing-edge'),{protocol:'HTTPS',access:'R'});
object('component','current').logic=[{id:'request',component:'current',source:'docs/flow.md',steps:[
  {id:'ready',label:'Ready',lane:'API',order:0},{id:'done',label:'Done',lane:'API',order:1}
],transitions:[{id:'finish',from:'ready',to:'done',guard:'Valid request'}]}];draw()`);
assert.ok(part('existing-edge').children.some(n=>n.tagName==='title'&&n.textContent==='Current traffic · HTTPS · R'));
run("target={kind:'component',id:'current'};openEditor()");
assert.ok(get('context').textContent.includes('request · docs/flow.md'));
assert.ok(get('context').textContent.includes('API: Ready [ready] → API: Done [done] · Valid request'));
run('closeEditor()');
run(`const current=object('component','current'),logic=current.logic[0];
logic.steps.push({id:'worker-retry',label:'Retry',kind:'state',lane:'Worker',order:0},
                 {id:'api-retry',label:'Retry',kind:'state',lane:'API',order:2});
current.before={...current,logic:[{...logic,transitions:[{id:'finish',from:'ready',to:'worker-retry'}]}]};
logic.transitions=[{id:'finish',from:'ready',to:'api-retry'}];
current.change='changed';openElement('component','current');`);
const transitionRow=get('change-detail').children[0].children.find(row=>row.children[0].textContent==='logic');
assert.ok(transitionRow.children[1].textContent.includes('→ Worker: Retry [worker-retry]'));
assert.ok(transitionRow.children[2].textContent.includes('→ API: Retry [api-retry]'));
run("closeEditor();const restored=object('component','current');delete restored.before;delete restored.change;");
run(`const reordered=object('component','current');
const retries=[{id:'first-retry',label:'Retry',kind:'state',lane:'API',order:0},
               {id:'second-retry',label:'Retry',kind:'state',lane:'API',order:1}];
reordered.before={...reordered,logic:[{...reordered.logic[0],steps:retries,transitions:[]}]};
reordered.logic=[{...reordered.logic[0],steps:retries.map(step=>({...step,order:1-step.order})),transitions:[]}];
reordered.change='changed';openElement('component','current');`);
const orderRow=get('change-detail').children[0].children.find(row=>row.children[0].textContent==='logic');
assert.ok(orderRow.children[1].textContent.includes('Retry [first-retry] · 0'));
assert.ok(orderRow.children[2].textContent.includes('Retry [first-retry] · 1'));
run("closeEditor();delete reordered.before;delete reordered.change;");
const replies={'/api/history':{revisions:[{revision:3,date:'2026-11-18',goal:'Goal B',run:'Run B',accepted_by:'Owner B',digest:'sha256:x'}]},
 '/api/history?revision=3':{revision:3,base_revision:2,date:'2026-11-18',goal:'Goal B',run:'Run B',accepted_by:'Owner B',architecture:fixture.architecture,layouts:fixture.layouts,read_only:true},
 '/api/conformance':{present:true,revision:4,components:[{id:'current',status:'built'},{id:'untouched',status:'differs from the architecture'},{id:'removed',status:'not built'}]}};
const asked=[];context.fetch=async path=>{asked.push(path);return {ok:true,json:async()=>JSON.parse(JSON.stringify(replies[path]))};};
await run('historyAt=0;progressAt=0;Promise.all([loadHistory(),loadProgress()])');
assert.ok(part('current').children.some(n=>n.textContent==='built'));
assert.ok(part('untouched').children.some(n=>n.textContent==='differs from the architecture'));
assert.ok(!part('removed').children.some(n=>n.textContent==='built'));
const entry=get('history-list').children[0].children[0];
assert.ok(entry.children[0].textContent.includes('Accepted by: Owner B'));assert.equal(entry.disabled,false);
entry.onclick();await new Promise(r=>setTimeout(r,0));await new Promise(r=>setTimeout(r,0));
assert.ok(asked.includes('/api/history?revision=3'));
assert.equal(get('revision-bar').textContent,'rev 3 · current');assert.equal(run('state.revision'),17);
get('history-live').onclick();assert.equal(get('revision-bar').textContent,'rev 3 → 4 · proposed');
await checkLateHistory(run,get,context);
run('state.current=true;state.read_only=true;state.base_revision=3;draw()');assert.equal(get('revision-bar').textContent,'rev 4 · current');
// Archived requests may finish in any order, including after returning to live.
const pending=new Map();
context.fetch=url=>new Promise(resolve=>pending.set(url,resolve));
const archive=revision=>({ok:true,json:async()=>({...replies['/api/history?revision=3'],revision})});
run('fetchedHistory=[{revision:1},{revision:2},{revision:3}];renderHistory()');
const historyButton=revision=>get('history-list').children.map(li=>li.children[0]).find(b=>b?.textContent==='rev '+revision);
historyButton(1).onclick();historyButton(2).onclick();
run('fetchedHistory=fetchedHistory.map(entry=>({...entry}))'); // A list refresh replaces entries.
pending.get('/api/history?revision=2')(archive(2));await tick();
assert.equal(get('revision-bar').textContent,'rev 2 · current');
pending.get('/api/history?revision=1')(archive(1));await tick();
assert.equal(run('selectedHistory'),2);
historyButton(3).onclick();get('history-live').onclick();
pending.get('/api/history?revision=3')(archive(3));await tick();
assert.equal(run('selectedHistory'),null);

})().catch(e=>{console.error(e);process.exit(1);});

// The optional Roomy layout and its failure path are independent of Chromium.
async function checkRoomy(fail){
 const elements=new Map(),get=id=>{
  if(id==='roomy-svg'||id==='logic-svg'){const svg=get('roomy-canvas').firstChild;return (svg?.id||svg?.getAttribute('id'))===id?svg:null;}
  if(id==='minimap-view')return get('minimap').children.find(n=>n.getAttribute('id')===id);
  if(id.startsWith('roomy-node-'))return get('roomy-svg')?.children.find(n=>n.id===id)||null;
  if(!elements.has(id))elements.set(id,new Element());
  return elements.get(id);
 };
 const doc={...document,getElementById:get,querySelector:get,body:new Element(),documentElement:{},importNode:svg=>svg};
 const context=pageContext(doc,'?token=fixture-token&layout=roomy'),run=code=>vm.runInContext(code,context);
 const architecture=JSON.parse(fs.readFileSync(process.argv[3],'utf8'));
 const child={id:'inside',name:'Nested part',parent:'edited'};
 architecture.architecture.components.push(child);
 architecture.digest='live-digest';
 const lane={id:'step',x:40,y:60,width:240,height:112};
 const logic={ends:{transition:['step','next']},source:'Task lifecycle fixture',actors:{step:'developer'},labels:{step:'ready → working',next:'review'},kinds:{step:'lane step',next:'state'},links:{current:['Task actor lanes']},layouts:{
  'Task actor lanes':{version:'logic-1',width:600,height:240,nodes:[lane],edges:[]},
  'Task state machine':{version:'logic-1',width:750,height:280,nodes:[lane,{...lane,id:'next',x:380}],edges:[{id:'transition',caption:'developer guard',label_at:[300,220],points:[[160,172],[160,220],[480,220],[480,172]]}]}
 }};
 const firstFinding={id:'f1',title:'Unexpected dependency',evidence:'pkg/api.go:21',source:'reviewer',severity:'error',status:'fixing'};
 const secondFinding={id:'f2',title:'Check traffic',evidence:'pkg/api.go',source:'conformance',severity:'warning',status:'open'};
 const evidence={logic,findings:{current:[firstFinding,secondFinding],'existing-edge':[secondFinding]},areas:{edited:[firstFinding,secondFinding]},functions:{current:[{title:'Serve',status:'works'},{title:'Publish',status:'partial'}]}};
 Object.assign(architecture.architecture.connections[0],{protocol:'HTTPS',access:'R'});
 architecture.architecture.connections.push({id:'external',source:'inside',target:'current',label:'Send results'});
 architecture.ui={
  components:{current:{name:'Service distant',responsibility:'Reçoit les résultats'}},
  connections:{'existing-edge':{label:'Trafic en cours',caption:'Trafic'},external:{label:'Envoyer les résultats',caption:'Résultats'}}
 };
 architecture.layouts['sub:edited']={version:'nested-layout',width:400,height:200,nodes:[{id:child.id,x:20,y:20,width:200,height:80}],edges:[]};
 context.fixture=architecture;
 const posts=[],drawings=[];
 let holdDrawing=false,finish;
 const makeSVG=body=>{
  const svg=new Element('svg');svg.id='roomy-svg';svg.localName='svg';
  svg.setAttribute('width',500);svg.setAttribute('height',400);
  for(const [list,kind,prefix] of [[body.components,'component','node'],[body.connections,'connection','edge']]){
   for(const item of list){
    const group=new Element('g');group.id='roomy-'+prefix+'-'+item.id;group.dataset={id:item.id,kind,...(kind==='connection'?{from:item.source,to:item.target}:{})};group.scrollIntoView=()=>{};
    const shape=new Element(kind==='component'?'rect':'path');
    for(const [key,value] of Object.entries({x:48,y:64,width:180,height:80}))shape.setAttribute(key,value);
    group.append(shape);
    if(body.components.some(c=>c.parent===item.id)){
     group.dataset.role='area';
     const header=new Element('rect');
     for(const [key,value] of Object.entries({x:62,y:77,width:98,height:30}))header.setAttribute(key,value);
     group.append(header);
    }
    group.querySelector=selector=>group.children.find(n=>selector==='.'+n.attributes.class||selector===n.tagName)||null;
    svg.append(group);
   }
  }
  for(const edge of body.connections){
   const caption=new Element('g'),rect=new Element('rect');caption.dataset.edge=edge.id;
   for(const [key,value] of Object.entries({x:240,y:100,width:120,height:26}))rect.setAttribute(key,value);
   caption.append(rect);svg.append(caption);
  }
  svg.querySelector=selector=>svg.children.find(n=>selector==='.'+n.getAttribute('class')||n.dataset.edge&&selector==='[data-edge="'+n.dataset.edge+'"]')||null;
  return svg;
 };
 context.DOMParser=class {parseFromString(svg){return {documentElement:svg};}};
 context.fetch=(url,opt)=>{
  if(url==='/api/builders')return Promise.resolve({ok:true,json:async()=>({})});
  if(url.startsWith('/api/workspace')){
   assert.equal(opt.headers.Authorization,'Bearer fixture-token');
   const data=url.includes('?')?{revision:Number(url.split('=').at(-1)),logic,findings:{},areas:{}}:{digest:run('state.digest'),...evidence};
   return Promise.resolve({ok:true,json:async()=>data});
  }
  const body=JSON.parse(opt.body);
  if(url==='/api/roomy'){
   drawings.push(body);
   const reply=()=>({ok:!fail,status:503,json:async()=>({svg:makeSVG(body)})});
   if(drawings.length===1||holdDrawing)return new Promise(resolve=>{finish=()=>resolve(reply());});
   return Promise.resolve(reply());
  }
  assert.equal(url,'/api/review');posts.push(body);
  const next=JSON.parse(JSON.stringify(run('state')));
  if(body.action==='submit')next.comments.push({id:'request',...body,status:'answered',resolved:true,reply:'Done'});
  if(body.action==='approve')next.approved=true;
  return Promise.resolve({ok:true,json:async()=>next});
 };
 run(script);
 run('state=fixture;draw()');
 assert.equal(drawings.length,1);
 assert.ok('hidden' in get('diagram').attributes);
 assert.equal(get('diagram').children.length,0,'classic must not be drawn while roomy loads');
 const pending=run('roomyPending');
 if(!fail){
  get('search').value='Service distant';get('search').oninput();
  get('search-results').children[0].children[0].onclick();
  run('state.history=[{revision:3,architecture:state.architecture,layouts:state.layouts,ui:state.ui}];renderHistory()');
  get('history-list').children[0].children[0].onclick();
 }
 finish();await pending;await settle();
 if(fail){
  assert.ok(!('hidden' in get('diagram').attributes));
  assert.ok(get('diagram').children.some(n=>n.dataset.id==='edited'));
  assert.equal(get('roomy-canvas').hidden,true);
  assert.match(get('message').textContent,/Could not load the roomy layout/);
  assert.equal(get('message').className,'error');
  run("notice('');draw()");
  assert.match(get('message').textContent,/Showing the classic layout/);
  assert.equal(drawings.length,1,'redrawing the fallback must not retry a failed renderer');
  // Classic drawing: the wheel scrolls, Shift+wheel scrolls sideways, Ctrl or Cmd+wheel zooms.
  run("cam={s:1,x:0,y:0}");
  run("$('diagram').onwheel({deltaY:50,deltaX:0,preventDefault(){}})");assert.equal(run('[cam.s,cam.x,cam.y].join()'),'1,0,50');
  run("$('diagram').onwheel({shiftKey:true,deltaY:30,deltaX:0,preventDefault(){}})");assert.equal(run('[cam.s,cam.x,cam.y].join()'),'1,30,50');
  run("$('diagram').onwheel({metaKey:true,deltaY:-100,deltaX:0,clientX:0,clientY:0,preventDefault(){}})");assert.ok(run('cam.s')>1.6&&run('cam.s')<1.7,'one notch zooms by at most about 1.6x');
  for(let i=0;i<20;i++)run("$('diagram').onwheel({ctrlKey:true,deltaY:100,deltaX:0,clientX:0,clientY:0,preventDefault(){}})");
  assert.equal(run('cam.s'),0.25,'zoom stops at 25%');
  return;
 }
 assert.equal(run('selectedHistory'),3);
 assert.equal(get('editor').hidden,true,'a live search must not reopen the editor in history');
 assert.equal(run('target'),null);
 get('history-live').onclick();
 await run('roomyPending');await settle();
 run('delete state.history');
 assert.ok(get('roomy-svg'));
 assert.equal(get('mode-technical').getAttribute('aria-pressed'),'true');
 assert.equal(get('zoom').hidden,false);assert.equal(get('minimap-box').hidden,false);
 // A replacement proposal must be drawn before it can be accepted.
 holdDrawing=true;
 run("state={...state,revision:5,digest:'replacement-digest'};draw()");
 assert.equal(get('approve').disabled,true);
 assert.match(get('accept-summary').textContent,/Wait for the Technical drawing/);
 await get('approve').onclick();
 assert.equal(posts.length,0);
 // Start a jump during that draw, then change modes before it completes.
 get('search').value='Service distant';get('search').oninput();
 get('search-results').children[0].children[0].onclick();
 get('mode-logic').onclick();
 finish();await settle();
 assert.equal(get('mode-logic').getAttribute('aria-pressed'),'true');
 assert.equal(get('editor').hidden,true,'a pending Technical jump must not open an editor in Logic');
 assert.equal(run('target'),null);
 holdDrawing=false;
 get('mode-technical').onclick();await run('roomyPending');
 assert.equal(get('approve').disabled,false);

 const svg=get('roomy-svg'),host=get('roomy-canvas');
 get('zoom-in').onclick();assert.equal(svg.getAttribute('width'),'650');
 assert.equal(get('zoom-level').textContent,'130%');
 get('zoom-out').onclick();assert.equal(get('zoom-level').textContent,'100%');
 host.clientWidth=250;host.clientHeight=200;
 run('roomyWheel({ctrlKey:true,deltaY:-30,clientX:80,clientY:100,preventDefault(){globalThis.prevented=true}})');
 assert.equal(context.prevented,true);assert.ok(Number(svg.getAttribute('width'))>500);
 run('roomyWheel({metaKey:true,deltaY:30,clientX:80,clientY:100,preventDefault(){}})');
 assert.equal(get('zoom-level').textContent,'100%');
 run('roomyWheel({deltaY:-30,preventDefault(){throw Error("ordinary wheel must scroll")}})');
 // Shift+wheel scrolls sideways; zoom stays between 25% and 400%.
 host.scrollLeft=0;context.prevented=false;
 run('roomyWheel({shiftKey:true,deltaX:0,deltaY:40,preventDefault(){globalThis.prevented=true}})');
 assert.equal(context.prevented,true);assert.equal(host.scrollLeft,40);
 for(let i=0;i<12;i++)get('zoom-out').onclick();
 assert.equal(get('zoom-level').textContent,'25%');
 for(let i=0;i<12;i++)get('zoom-in').onclick();
 assert.equal(get('zoom-level').textContent,'400%');
 get('zoom-actual').onclick();assert.equal(get('zoom-level').textContent,'100%');
 // Dragging pans the scroll container, and the click that ends a drag selects nothing.
 host.scrollLeft=100;host.scrollTop=100;
 run("roomyPointerDown({pointerId:1,pointerType:'mouse',button:0,clientX:100,clientY:100,target:{}})");
 run("roomyPointerMove({pointerId:1,clientX:102,clientY:101})");
 assert.equal(host.scrollLeft,100,'a small move is still a click');
 run("roomyPointerMove({pointerId:1,clientX:60,clientY:70})");
 assert.equal(host.scrollLeft,140);assert.equal(host.scrollTop,130);assert.match(host.className,/panning/);
 run("roomyPointerUp({pointerId:1})");assert.doesNotMatch(host.className,/panning/);
 let swallowed=false;run('roomySwallowClick')({stopPropagation(){swallowed=true;},preventDefault(){}});
 assert.equal(swallowed,true,'the click after a drag must not select');
 await new Promise(r=>setTimeout(r,1));
 // Two fingers pinch-zoom.
 run("roomyPointerDown({pointerId:2,pointerType:'touch',clientX:100,clientY:100,target:{}});roomyPointerDown({pointerId:3,pointerType:'touch',clientX:140,clientY:100,target:{}})");
 run("roomyPointerMove({pointerId:3,clientX:180,clientY:100})");
 assert.equal(get('zoom-level').textContent,'200%');
 run("roomyPointerUp({pointerId:2});roomyPointerUp({pointerId:3})");
 await new Promise(r=>setTimeout(r,1));
 get('zoom-actual').onclick();
 get('zoom-actual').onclick();assert.equal(get('zoom-level').textContent,'100%');
 const mini=get('minimap');mini.createSVGPoint=()=>({matrixTransform(){return{x:this.x,y:this.y};}});
 mini.getScreenCTM=()=>({inverse(){}});
 mini.onpointerdown({pointerId:7,clientX:280,clientY:240});mini.onpointerup();
 assert.equal(host.scrollLeft,155);assert.equal(host.scrollTop,140);
 assert.equal(get('minimap-view').getAttribute('x'),'155');
 host.scrollLeft=20;host.onscroll();assert.equal(get('minimap-view').getAttribute('x'),'20');
 get('fit').onclick();
 assert.equal(get('roomy-canvas').hidden,true,'Fit switches to the readable Classic layout');
 assert.ok(parseInt(get('zoom-level').textContent)>=75);
 get('layout-mode').onclick();await run('roomyPending');
 const markers=()=>get('roomy-svg').querySelector('.workspace-markers').children;
 const findMarker=label=>markers().find(n=>n.getAttribute('aria-label').includes(label));
 const block=findMarker('Service distant · 2 findings'),edge=findMarker('Trafic en cours · 1 finding');
 assert.match(block.className,/workspace-error/);assert.equal(block.children[1].textContent,'! 2');
 assert.match(edge.className,/workspace-warning/);assert.equal(edge.children[1].textContent,'!');
 assert.ok(markers().some(n=>n!==block&&n.getAttribute('aria-label').includes('2 findings')),'area header shows a count');
 block.getBoundingClientRect=()=>({left:150,right:170,top:100,bottom:120});
 const popup=get('finding-popup'),close=get('finding-close');
 popup.append(close);
 let focused;close.focus=()=>{focused=close;};
 block.onkeydown({key:' ',preventDefault(){},stopPropagation(){}});
 assert.equal(get('finding-popup').hidden,false);
 assert.equal(get('finding-popup').style.left,'178px');
 assert.equal(get('finding-popup').style.top,'100px');
 assert.equal(get('finding-details').children[0].children[0].textContent,firstFinding.title);
 assert.match(get('finding-details').children[0].children[1].textContent,/pkg\/api.go:21\nreviewer · error · fixing/);
 popup.scrollTop=0;
 const originalScroll=host.scrollTop;
 assert.equal(focused,close);
 let prevented=false;
 doc.onkeydown({key:'ArrowDown',target:focused,preventDefault(){prevented=true;}});
 assert.equal(prevented,true);
 assert.ok(popup.scrollTop>0,'Down from the focused close button scrolls the finding evidence');
 assert.equal(host.scrollTop,originalScroll,'popup navigation must leave the diagram in place');
 assert.equal(popup.hidden,false);
 doc.onkeydown({key:'Escape'});assert.equal(get('finding-popup').hidden,true);
 edge.onclick({stopPropagation(){}});assert.equal(get('finding-details').children[0].children[0].textContent,secondFinding.title);
 get('finding-close').onclick();
 const functions=findMarker('Service distant · 2 functions · partial');
 assert.match(functions.className,/workspace-partial/);
 functions.onclick({stopPropagation(){}});assert.equal(get('finding-details').children[1].textContent,'Publish · partial');
 assert.equal(run('target'),null,'inspection must not select a comment target');
 get('mode-hybrid').onclick();assert.equal(get('mode-hybrid').getAttribute('aria-pressed'),'true');
 assert.equal(get('approve').disabled,true);
 assert.match(get('accept-summary').textContent,/Return to Technical/);
 await get('approve').onclick();assert.equal(posts.length,0);
 findMarker('Open lifecycle for Service distant').onclick({stopPropagation(){}});
 assert.equal(get('mode-logic').getAttribute('aria-pressed'),'true');
 assert.equal(get('logic-view').value,'Task actor lanes');assert.equal(get('logic-source').textContent,logic.source);
 assert.ok(get('logic-svg').children.some(n=>n.className==='band'&&n.children[1].textContent==='developer'));
 assert.equal(get('approve').disabled,true);
 assert.match(get('accept-summary').textContent,/Return to Technical/);
 await get('approve').onclick();assert.equal(posts.length,0);
 get('logic-view').value='Task state machine';get('logic-view').onchange();
 assert.ok(get('logic-svg').children.some(n=>n.textContent==='developer guard'));
 // A logic step is selectable: it lights its transitions and shows its details.
 const step=get('logic-svg').children.find(n=>n.dataset.id==='step'&&n.className==='node');
 assert.equal(step.getAttribute('tabindex'),'0');assert.equal(step.getAttribute('role'),'button');
 step.onkeydown({key:'Enter',preventDefault(){}});
 assert.equal(run('logicSelected'),'step');assert.equal(get('finding-popup').hidden,false);
 assert.equal(get('finding-title').textContent,'ready → working');
 const rows=Object.fromEntries(get('finding-details').children.map(r=>[r.children[0].textContent,r.children[1].textContent]));
 assert.equal(rows.Kind,'lane step');assert.equal(rows.Lane,'developer');assert.equal(rows.Outgoing,'review · developer guard');assert.equal(rows.Incoming,'None');
 assert.match(get('logic-svg').className,/focusing/);
 const lit=id=>/\blit\b/.test(get('logic-svg').children.find(n=>n.dataset.id===id).className);
 assert.ok(lit('transition')&&lit('next'),'the step lights its transition and the next step');
 doc.onkeydown({key:'Escape'});
 assert.equal(get('finding-popup').hidden,true);assert.equal(run('logicSelected'),null);assert.doesNotMatch(get('logic-svg').className,/focusing/);
 const caption=get('logic-svg').children.find(n=>n.dataset.edge==='transition');
 caption.onclick({stopPropagation(){}});
 assert.equal(run('logicSelected'),'transition');
 const edgeRows=Object.fromEntries(get('finding-details').children.map(r=>[r.children[0].textContent,r.children[1].textContent]));
 assert.equal(edgeRows.From,'ready → working');assert.equal(edgeRows.To,'review');
 run('roomyEmptyClick({target:{closest:()=>null}})');
 assert.equal(run('logicSelected'),null,'a click on empty space clears the selection');
 get('mode-technical').onclick();await run('roomyPending');
 assert.equal(get('logic-controls').hidden,true);assert.ok(get('roomy-svg'));
 assert.equal(drawings[0].components.find(c=>c.id==='current').name,'Service distant');
 assert.equal(drawings[0].components.find(c=>c.id==='current').responsibility,'Reçoit les résultats');
 assert.equal(drawings[0].connections.find(c=>c.id==='existing-edge').label,'Trafic');
 assert.equal(architecture.architecture.connections[0].label,'Current traffic');
 const connection=get('roomy-svg').children.find(n=>n.dataset.id==='existing-edge');
 assert.equal(connection.getAttribute('aria-label'),'Trafic en cours · HTTPS · R');
 assert.equal(get('layout-mode').textContent,'Classic layout');
 get('layout-mode').onclick();
 assert.equal(get('roomy-canvas').hidden,true);
 assert.equal(get('layout-mode').textContent,'Roomy layout');
 get('layout-mode').onclick();
 await run('roomyPending');
 assert.equal(get('roomy-canvas').hidden,false);
 assert.equal(get('change-legend').hidden,false);
 get('only-changes').checked=true;get('only-changes').onchange();
 assert.equal(get('roomy-node-untouched').style.display,'none');
 assert.match(get('roomy-node-edited').className,/roomy-changed/);
 get('only-changes').checked=false;get('only-changes').onchange();
 assert.equal(get('roomy-node-untouched').style.display,'');
 get('roomy-node-edited').onkeydown({key:'Enter',preventDefault(){}});
 assert.equal(run('target.id'),'edited');
 // The chosen part and its connections stay lit; the rest of the drawing dims.
 assert.match(get('roomy-svg').className,/focusing/);
 assert.match(get('roomy-node-edited').className,/\blit\b/);
 for(const g of get('roomy-svg').children.filter(n=>n.dataset.kind==='connection'))
  assert.equal(/\blit\b/.test(g.className),g.dataset.from==='edited'||g.dataset.to==='edited',`connection ${g.dataset.id} lit state`);
 assert.ok(get('roomy-svg').children.some(n=>n.dataset.kind==='component'&&n.dataset.id!=='edited'&&!/\blit\b/.test(n.className)),'unrelated parts must dim');
 assert.equal(get('change-detail').hidden,false);
 assert.equal(get('open-sub').hidden,false);
 await get('open-sub').onclick();await run('roomyPending');
 assert.equal(run('view'),'sub:edited');
 assert.deepEqual(drawings.at(-1).components.map(c=>c.id),['edited','inside']);
 const ports=get('roomy-svg').children.filter(n=>n.dataset.port==='current');
 const outgoing=ports.find(n=>n.getAttribute('aria-label')==='→ Service distant: Résultats');
 const incoming=ports.find(n=>n.getAttribute('aria-label')==='Service distant: Trafic →');
 assert.ok(outgoing&&incoming,'both directions of external traffic must have labelled ports');
 for(const port of [outgoing,incoming]){
  assert.equal(port.getAttribute('tabindex'),'0');
  const [x,y,w,h]=get('roomy-svg').getAttribute('viewBox').split(' ').map(Number),rect=port.children[1].attributes;
  assert.ok(+rect.x>=x&&+rect.x+ +rect.width<=x+w&&+rect.y>=y&&+rect.y+ +rect.height<=y+h,'the port must fit inside the diagram');
 }
 assert.match(outgoing.children[0].getAttribute('d'),/^M228 104 /,'the outgoing stub starts on the child box');
 get('roomy-node-inside').onclick();
 assert.equal(run('target.layout_version'),'nested-layout');
 get('request-type').value='change';
 get('request-text').value='Clarify this part';
 await get('submit').onclick();
 assert.equal(posts.at(-1).action,'submit');
 assert.equal(posts.at(-1).request_type,'change');
 assert.equal(posts.at(-1).target.diagram_id,'sub:edited');
 assert.equal(posts.at(-1).target.id,'inside');
 await outgoing.onclick();
 assert.equal(run('path.length'),0);
 assert.equal(run('target.id'),'current');
 await run("navigate(['edited']);roomyPending");
 const keyboardPort=get('roomy-svg').children.find(n=>n.getAttribute('aria-label')==='Service distant: Trafic →');
 await keyboardPort.onkeydown({key:'Enter',preventDefault(){}});
 assert.equal(run('path.length'),0);
 assert.equal(run('target.id'),'current');
 run("state.history=[{revision:3,architecture:state.architecture,layouts:state.layouts}];renderHistory();$('history-panel').hidden=true;$('history-open').onclick()");
 assert.equal(get('history-panel').hidden,false);
 get('history-list').children[0].children[0].onclick();
 assert.equal(get('approve').disabled,true);
 await run('roomyPending');await settle();assert.ok(get('roomy-svg'));
 assert.equal(get('roomy-svg').querySelector('.workspace-markers').children.length,0,'history must not receive live annotations');
 get('mode-logic').onclick();assert.ok(get('logic-svg'));assert.equal(get('approve').disabled,true);
 get('mode-technical').onclick();await run('roomyPending');
 get('history-live').onclick();await run('roomyPending');
 assert.equal(get('approve').disabled,false);
 run('delete state.history');
 await checkLateHistory(run,get,context);
 await get('approve').onclick();
 assert.equal(posts.at(-1).action,'approve');
 assert.equal(posts.at(-1).revision,5);
 assert.equal(posts.at(-1).digest,'replacement-digest');
 assert.equal(get('approve').textContent,'✓ Accepted');
 assert.equal(get('message').textContent,'');
}
async function checkRequestControls(){
 const nodes=new Map(),get=id=>{if(!nodes.has(id))nodes.set(id,new Element());return nodes.get(id);};
 const doc={...document,getElementById:get,querySelector:get,body:new Element(),documentElement:{}};
 const context=pageContext(doc,'?layout=classic');
 vm.runInContext(script,context);
 const run=code=>vm.runInContext(code,context);
 const saved=JSON.parse(JSON.stringify(fixture));
 saved.comments=[{id:'running-request',revision:saved.revision,digest:saved.digest,
   target:{kind:'component',id:'current'},request_type:'comment',comment:'What does this do?',status:'running',resolved:false}];
 const picker={supported:true,options:[
   {id:'claude',glyph:'✳',available:true,limit:'72% left'},
   {id:'codex',glyph:'⬡',available:true,limit:'2.5% left'},
   {id:'agy',glyph:'◆',available:false,limit:'55% left · Stale',reason:'not installed'},
   {id:'opencode',glyph:'●',available:true,limit:'Not exposed'}
 ]};
 context.requestState=saved;
 const actions=[];
 context.fetch=async (url,opt)=>{
  if(url==='/api/builders')return {ok:true,json:async()=>picker};
  assert.equal(url,'/api/review');
  const body=JSON.parse(opt.body);actions.push(body.action);
  assert.equal(body.request_id,body.action==='retry'?'running-request':'retry-request');
  if(body.action==='retry'){
   const original=saved.comments[0];
   // As the server does: only a change request reopens an accepted page.
   if(original.request_type!=='comment')saved.approved=false;
   saved.comments=[{...original,withdrawn:true,resolved:true,superseded_by:'retry-request'},
      {...original,id:'retry-request',retry_of:original.id,status:'running',withdrawn:false,resolved:false}];
  }else{
   saved.comments[1]={...saved.comments[1],withdrawn:true,resolved:true};
  }
  return {ok:true,json:async()=>saved};
 };
 run("state=requestState;draw();openElement('component','current')");
 await run('loadBuilders()');
 run("renderBuilders('current')");
 assert.deepEqual(get('builder-options').children.map(label=>label.children[2].textContent),
  ['72% left','2.5% left','55% left · Stale · unavailable · not installed','Not exposed']);
 assert.equal(get('withdraw').hidden,false);
 assert.equal(get('retry').hidden,false);
 assert.equal(get('submit').disabled,true);
 assert.equal(get('approve').disabled,true);
 saved.comments[0].status='not_answered';
 run('draw();showResults()');
 assert.equal(get('result').textContent,'The Marshal did not answer this request.');
 // A request that was not answered keeps what the owner typed (issue #559).
 assert.equal(get('request-text').value,'What does this do?');
 assert.equal(get('request-type').value,'comment');
 assert.equal(get('submit').disabled,false);
 assert.equal(get('approve').disabled,true);
 saved.manual=true;
 for(const status of ['running','needs_clarification','not_answered']){
  saved.comments[0].status=status;
  run('draw();showResults()');
  assert.equal(get('approve').disabled,false,`Manual Accept with ${status} feedback`);
  assert.equal(get('withdraw').hidden,false);
  assert.equal(get('retry').hidden,false);
 }
 const questions=['Which part should own the compatibility behavior?', 'Should the existing API stay available?'];
 Object.assign(saved.comments[0],{status:'needs_clarification',reply:'Two details are needed.',questions});
 run('draw();showResults()');
 assert.equal(get('result').textContent,['Two details are needed.',...questions.map((q,i)=>`${i+1}. ${q}`)].join('\n\n'));
 assert.equal(get('request-type').value,'');
 assert.equal(get('request-type').disabled,false);
 assert.equal(get('submit').textContent,'Send answer');
 const requestFetch=context.fetch;
 context.fetch=async(url,opt)=>{
  const body=JSON.parse(opt.body);
  assert.equal(url,'/api/review');
  assert.equal(body.action,'approve');
  assert.equal(body.revision,saved.revision);
  assert.equal(body.digest,saved.digest);
  return {ok:true,json:async()=>({...saved,approved:true})};
 };
 await get('approve').onclick();
 assert.equal(get('approve').textContent,'✓ Accepted');
 assert.equal(get('message').textContent,'');
 context.fetch=requestFetch;
 saved.manual=false;
 run('state=requestState');
 // Retrying a withdrawn comment on an accepted architecture asks nothing and
 // leaves it accepted: a comment never reopens it (issue #559).
 saved.comments[0].withdrawn=saved.comments[0].resolved=saved.approved=true;
 run('draw();showResults()');
 let asked=0;
 context.confirm=()=>{asked++;return false;};
 await get('retry').onclick();
 assert.equal(asked,0);
 assert.deepEqual(actions,['retry']);
 assert.equal(get('submit').disabled,true);
 assert.equal(get('approve').textContent,'✓ Accepted');
 await get('withdraw').onclick();
 assert.deepEqual(actions,['retry','withdraw']);
 assert.equal(get('submit').disabled,false);
 assert.equal(get('approve').textContent,'✓ Accepted');
 assert.equal(get('busy').textContent,'');
 // A change request still asks before it reopens the accepted architecture.
 get('request-type').value='change';get('request-text').value='Rename it.';
 await get('submit').onclick();
 assert.equal(asked,1);
 assert.deepEqual(actions,['retry','withdraw']);
}
// Retry is validated on its own (issue #559): with edited text and a cleared
// type it resends the edited text with the retried request's type, and it
// never sets submitMissing or shows the Submit-only hint.
async function checkRetryWithoutSubmitHint(){
 const nodes=new Map(),get=id=>{if(!nodes.has(id))nodes.set(id,new Element());return nodes.get(id);};
 const doc={...document,getElementById:get,querySelector:get,body:new Element(),documentElement:{}};
 const context=pageContext(doc,'?layout=classic');
 vm.runInContext(script,context);
 const run=code=>vm.runInContext(code,context),saved=JSON.parse(JSON.stringify(fixture));
 for(const type of ['comment','change']){
  saved.approved=false;
  saved.comments=[{id:'failed-'+type,revision:saved.revision,digest:saved.digest,
    target:{kind:'component',id:'current',diagram_id:'architecture',layout_version:saved.layouts.architecture.version},
    request_type:type,comment:'What does this do?',status:'not_answered',resolved:false}];
  const posts=[];
  context.requestState=saved;context.confirm=()=>true;
  context.fetch=async(url,opt)=>{
   if(url!=='/api/review')return {ok:true,json:async()=>({})};
   const body=JSON.parse(opt.body);posts.push(body);
   saved.comments=[...saved.comments,{id:'n'+posts.length,revision:saved.revision,digest:saved.digest,target:body.target,
     request_type:body.request_type,comment:body.comment,status:'answered',reply:'Done.',resolved:true}];
   return {ok:true,json:async()=>saved};
  };
  run("state=requestState;draw();openElement('component','current')");
  assert.equal(get('request-text').value,'What does this do?',type);
  assert.equal(get('request-type').value,type);
  get('request-type').value='';get('request-text').value='What does this part own?';
  get('request-text').oninput();
  await get('retry').onclick();
  assert.equal(run('typeof submitMissing'),'undefined',type);
  assert.equal(get('submit-hint').hidden,true,type);
  assert.notEqual(get('submit-hint').textContent,'Choose Comment or Change request first.',type);
  assert.equal(posts.length,1,type);
  assert.equal(posts[0].action,'submit',type);
  assert.equal(posts[0].request_type,type);
  assert.equal(posts[0].comment,'What does this part own?');
  // Typing after a Retry still names nothing missing.
  get('request-text').value='More';get('request-text').oninput();
  assert.equal(get('submit-hint').hidden,true,type);
  run('closeEditor()');
 }
 // A hint left from an earlier Submit goes away on Retry.
 saved.comments=[{id:'failed-again',revision:saved.revision,digest:saved.digest,
   target:{kind:'component',id:'current',diagram_id:'architecture',layout_version:saved.layouts.architecture.version},
   request_type:'comment',comment:'Why?',status:'not_answered',resolved:false}];
 run("state=requestState;draw();openElement('component','current')");
 get('request-type').value='';get('request-text').value='Why not?';
 await get('submit').onclick();
 assert.equal(get('submit-hint').textContent,'Choose Comment or Change request first.');
 await get('retry').onclick();
 assert.equal(get('submit-hint').hidden,true);
 assert.equal(get('submit-hint').textContent,'');
}
// Submit's validation messages exist only as the direct result of a Submit
// click (issue #559): input, a type change and Retry clear them, and no
// retained state can bring one back.
async function checkSubmitMessagesOneShot(){
 const nodes=new Map(),get=id=>{if(!nodes.has(id))nodes.set(id,new Element());return nodes.get(id);};
 const doc={...document,getElementById:get,querySelector:get,body:new Element(),documentElement:{}};
 const context=pageContext(doc,'?layout=classic');
 vm.runInContext(script,context);
 const run=code=>vm.runInContext(code,context),saved=JSON.parse(JSON.stringify(fixture));
 const choose='Choose Comment or Change request first.',empty='Write a comment or request first.';
 saved.approved=false;
 saved.comments=[{id:'failed',revision:saved.revision,digest:saved.digest,
   target:{kind:'component',id:'current',diagram_id:'architecture',layout_version:saved.layouts.architecture.version},
   request_type:'comment',comment:'Why?',status:'not_answered',resolved:false}];
 const posts=[];
 context.requestState=saved;context.confirm=()=>true;
 context.fetch=async(url,opt)=>{
  if(url!=='/api/review')return {ok:true,json:async()=>({})};
  const body=JSON.parse(opt.body);posts.push(body);
  return {ok:true,json:async()=>saved};
 };
 run("state=requestState;draw();openElement('component','edited')");
 const none=label=>{
  assert.equal(get('submit-hint').hidden,true,label);
  assert.equal(get('submit-hint').textContent,'',label);
  assert.equal(get('form-error').hidden,true,label);
  assert.notEqual(get('message').textContent,choose,label);
 };
 none('fresh form');
 // 1. No type, 5001 characters, Submit: the length warning. Deleting one
 // character clears every message and the missing-type hint never appears.
 get('request-type').value='';get('request-text').value='x'.repeat(5001);get('request-text').oninput();
 none('typing over the limit shows only the count');
 assert.equal(get('request-count').textContent,'5001 / 5000 characters');
 await get('submit').onclick();
 assert.equal(get('submit-hint').textContent,'Too long by 1 characters: the limit is 5000. Shorten it to submit.');
 assert.equal(get('submit-hint').hidden,false);
 get('request-text').value='x'.repeat(5000);get('request-text').oninput();
 none('sequence 1 after deleting one character');
 assert.equal(get('request-count').textContent,'5000 / 5000 characters');
 run('draw();showResults()');
 none('sequence 1 after a redraw');
 // 2. Comment, empty text, Submit: the empty-text message. Clearing the type
 // clears every message and the missing-type hint never appears.
 get('request-type').value='comment';get('request-type').onchange();
 get('request-text').value='';get('request-text').oninput();
 await get('submit').onclick();
 assert.equal(get('submit-hint').textContent,empty);
 assert.equal(get('submit-hint').hidden,false);
 get('request-type').value='';get('request-type').onchange();
 none('sequence 2 after clearing the type');
 get('request-text').value='t';get('request-text').oninput();
 none('sequence 2 after typing');
 run('draw();showResults()');
 none('sequence 2 after a redraw');
 // 3. Retry with no type: it clears messages and produces none.
 run("closeEditor();openElement('component','current')");
 assert.equal(get('retry').hidden,false);
 get('request-type').value='';get('request-text').value='';get('request-text').oninput();
 await get('submit').onclick();
 assert.equal(get('submit-hint').textContent,choose);
 await get('retry').onclick();
 none('sequence 3 after Retry');
 assert.deepEqual(posts.map(p=>p.action),['retry']);
 // Retry with edited text over the limit and no type: nothing is sent and no
 // message appears, then or after the next keystroke.
 run("closeEditor();openElement('component','current')");
 get('message').textContent='';
 get('request-type').value='';get('request-text').value='y'.repeat(5001);get('request-text').oninput();
 await get('retry').onclick();
 none('Retry over the limit');
 assert.doesNotMatch(get('message').textContent,/Too long|Write a comment/);
 assert.deepEqual(posts.map(p=>p.action),['retry']);
 get('request-text').value='y'.repeat(5000);get('request-text').oninput();
 none('typing after Retry over the limit');
 // An actual Submit without a type still names it.
 get('request-type').value='';get('request-text').value='Something';get('request-text').oninput();
 await get('submit').onclick();
 assert.equal(get('submit-hint').textContent,choose);
 assert.equal(run('typeof submitMissing'),'undefined');
}
async function checkClarificationRevision(){
 const nodes=new Map(),get=id=>{if(!nodes.has(id))nodes.set(id,new Element());return nodes.get(id);};
 const doc={...document,getElementById:get,querySelector:get,body:new Element(),documentElement:{}};
 const context=pageContext(doc,'?layout=classic');
 vm.runInContext(script,context);
 const run=code=>vm.runInContext(code,context),saved=JSON.parse(JSON.stringify(fixture));
 // A model-drafted map has no contract revision.
 delete saved.base_revision;
 delete saved.architecture.source_contract;
 const anchor={kind:'component',id:'current',diagram_id:'architecture',layout_version:saved.layouts.architecture.version};
 const request={id:'question',target:anchor,request_type:'comment',comment:'Rename this part.',status:'needs_clarification',
   reply:'Please resend it as a change request.',questions:['What name should this part use?'],resolved:false};
 saved.comments=[request];
 let current=saved,post;
 context.requestState=saved;
 context.fetch=async(url,opt)=>{
  if(url!=='/api/review')return {ok:true,json:async()=>({})};
  if(opt.method==='POST'){
   post=JSON.parse(opt.body);
   current={...saved,comments:[{...request,resolved:true,superseded_by:'answer'},
     {...request,id:'answer',status:'running',followup_to:request.id}]};
  }
  return {ok:true,json:async()=>current};
 };
 run('state=requestState;draw()');
 const historyRequests=get('history-list').children.find(li=>li.children.some(child=>child.id==='history-requests'));
 const answer=historyRequests.children[1].children[0].children.find(button=>button.textContent==='Answer questions');
 await answer.onclick();
 assert.match(get('result').textContent,/What name should this part use\?/);
 get('request-text').value='Use the name Public interface.';
 await get('resend-change').onclick();
 assert.equal(post.followup_to,request.id);
 assert.deepEqual(post.target,anchor);
 assert.equal(post.request_type,'change');
 assert.equal(get('approve').disabled,true);
 current={...current,revision:5,digest:'new-digest',comments:[current.comments[0],
   {...current.comments[1],status:'proposed_change',resolved:true,reply:'Renamed the part.'}]};
 await run('refresh()');
 assert.equal(get('revision-bar').textContent,'rev 4 → 5 · proposed',get('message').textContent);
 assert.equal(get('approve').disabled,false,'the new proposal is ready for Accept');
}
async function checkRequestScope(){
 const nodes=new Map(),get=id=>{if(!nodes.has(id))nodes.set(id,new Element());return nodes.get(id);};
 const doc={...document,getElementById:get,querySelector:get,body:new Element(),documentElement:{}};
 const context=pageContext(doc,'?layout=classic');
 vm.runInContext(script,context);
 const run=code=>vm.runInContext(code,context),saved=JSON.parse(JSON.stringify(fixture));
 const ids=saved.architecture.components.map(c=>c.id);
 const [a,b]=['current','edited'];
 const anchor=id=>({kind:'component',id,diagram_id:'architecture',layout_version:saved.layouts.architecture.version});
 saved.comments=[{id:'q-a',target:anchor(a),request_type:'change',comment:'Rename it.',status:'needs_clarification',
   reply:'Which name?',questions:['Which name?'],resolved:false}];
 let posts=[];
 context.requestState=saved;
 context.fetch=async(url,opt)=>{
  if(url!=='/api/review')return {ok:true,json:async()=>({})};
  if(opt?.method==='POST'){
   const body=JSON.parse(opt.body);posts.push(body);
   saved.comments=[...saved.comments,{id:'n'+posts.length,target:body.target,request_type:body.request_type,comment:body.comment,
     status:'answered',reply:'Done.',resolved:true,...(body.followup_to?{followup_to:body.followup_to}:{})}];
  }
  return {ok:true,json:async()=>saved};
 };
 // R1: a placeholder, then the two real choices, each with its own label.
 run('state=requestState;draw();localize()');
 assert.deepEqual(get('request-type').options.map(o=>o.textContent),['Choose…','Comment','Change request']);
 // R2: the thread belongs to its own part only.
 run(`openElement('component','${a}')`);
 assert.equal(get('submit').textContent,'Send answer');
 assert.match(get('result').textContent,/Which name\?/);
 assert.match(get('request-about').textContent,/^Answer about: Current part/);
 run('closeEditor()');
 run(`openElement('component','${b}')`);
 assert.equal(get('submit').textContent,'Submit to Marshal');
 assert.equal(get('result').textContent,'');
 assert.match(get('request-about').textContent,/^Request about: /);
 assert.equal(get('withdraw').hidden,true);
 // Nothing is named missing before Submit is pressed (issue #559).
 assert.equal(get('submit-hint').hidden,true);
 assert.equal(get('submit-hint').textContent,'');
 assert.equal(get('request-count').textContent,'0 / 5000 characters');
 assert.match(get('other-requests').textContent,/1 open request on another part/);
 assert.equal(get('other-requests').hidden,false);
 // A fresh request on B is a new request, not an answer to A.
 get('request-type').value='change';get('request-text').value='Rename B.';
 await get('submit').onclick();
 assert.equal(posts.length,1);
 assert.equal(posts[0].followup_to,undefined);
 assert.equal(posts[0].target.id,b);
 assert.match(get('message').textContent,/Marshal answered/);
 // After an answer the empty form names nothing missing either.
 assert.equal(get('submit-hint').hidden,true);
 // The reply notice stays until the reply is opened, then it is removed.
 run(`closeEditor()`);
 assert.match(get('message').textContent,/Marshal answered/);
 run(`openElement('component','${b}')`);
 assert.equal(get('message').textContent,'');
 // The jump list opens A's thread, where Send answer names its part.
 run(`openElement('component','${b}')`);
 await get('other-requests').children.find(x=>x.tagName==='button').onclick();
 assert.equal(get('target-title').textContent,'Current part');
 assert.equal(get('submit').textContent,'Send answer');
 // Withdraw closes that thread and the form returns to a fresh request.
 saved.comments[0].resolved=false;
 context.fetch=async(url,opt)=>{
  const body=JSON.parse(opt.body);
  if(body.action==='withdraw')saved.comments[0]={...saved.comments[0],withdrawn:true,resolved:true};
  return {ok:true,json:async()=>saved};
 };
 await get('withdraw').onclick();
 assert.equal(get('submit').textContent,'Submit to Marshal');
 // R4/R5: an unchosen type is reported inside the panel, never silently.
 get('request-text').value='Something';
 // Typing alone names nothing missing; only Submit without a type does.
 get('request-text').oninput();
 assert.equal(get('submit-hint').hidden,true);
 const unsent=posts.length;
 await get('submit').onclick();
 assert.equal(posts.length,unsent);
 assert.equal(get('submit-hint').textContent,'Choose Comment or Change request first.');
 assert.equal(get('submit-hint').hidden,false);
 // Shown once, next to Submit: not repeated as a form error or a status line.
 assert.equal(get('form-error').hidden,true);
 assert.notEqual(get('message').textContent,'Choose Comment or Change request first.');
 // Choosing either type removes it at once, before any typing or Submit.
 for(const type of ['comment','change']){
  get('request-type').value='';
  await get('submit').onclick();
  assert.equal(get('submit-hint').hidden,false);
  get('request-type').value=type;get('request-type').onchange();
  assert.equal(get('submit-hint').hidden,true,type);
  assert.equal(get('submit-hint').textContent,'',type);
  assert.equal(get('request-text').value,'Something',type);
 }
 get('request-type').value='';get('request-type').onchange();
 // The owner's reproduction: Comment chosen, Submit with empty text, then the
 // type cleared. The missing-type hint stays hidden, since Submit was never
 // pressed without a type; clearing, typing and redrawing never raise it.
 get('request-type').value='comment';get('request-type').onchange();
 get('request-text').value='';get('request-text').oninput();
 const sentBefore=posts.length;
 await get('submit').onclick();
 assert.equal(posts.length,sentBefore);
 assert.equal(get('submit-hint').textContent,'Write a comment or request first.');
 get('request-type').value='';get('request-type').onchange();
 assert.notEqual(get('submit-hint').textContent,'Choose Comment or Change request first.');
 get('request-text').value='typed';get('request-text').oninput();
 assert.equal(get('submit-hint').hidden,true);
 run('draw()');run("renderSubmitHint(false)");
 assert.equal(get('submit-hint').hidden,true);
 // An actual Submit without a type shows it.
 await get('submit').onclick();
 assert.equal(get('submit-hint').textContent,'Choose Comment or Change request first.');
 assert.equal(get('submit-hint').hidden,false);
 get('request-type').value='change';get('request-type').onchange();
 assert.equal(get('submit-hint').hidden,true);
 get('request-type').value='';get('request-type').onchange();
 assert.equal(get('submit-hint').hidden,true);
 get('request-text').value='';get('request-text').oninput();
 // A text over the limit is counted live; Submit names it with the amount
 // and never sends it.
 get('request-type').value='comment';get('request-text').value='x'.repeat(5013);
 get('request-text').oninput();
 assert.equal(get('request-count').textContent,'5013 / 5000 characters');
 assert.match(get('request-count').className,/over/);
 assert.equal(get('submit-hint').hidden,true);
 const before=posts.length;
 await get('submit').onclick();
 assert.equal(posts.length,before);
 assert.equal(get('submit-hint').textContent,'Too long by 13 characters: the limit is 5000. Shorten it to submit.');
 // Characters are counted as the server counts them (code points).
 get('request-text').value='😀'.repeat(5000);
 get('request-text').oninput();
 assert.equal(get('request-count').textContent,'5000 / 5000 characters');
}
checkRoomy(false).then(()=>checkRoomy(true)).then(checkRequestControls).then(checkRetryWithoutSubmitHint).then(checkSubmitMessagesOneShot).then(checkClarificationRevision).then(checkRequestScope).catch(e=>{console.error(e);process.exit(1);});
