package web_test

import "testing"

const reopenSection = `page.dispose(); page = made.mountConsoleView(slot, board); show(places)`

func TestTaskDrafts(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`const places = {work:{ready:true,loaded:true,can:{plan:true,text:true,goon:true},tasks:[{id:"t",title:"Shop"}],runs:[{id:"r",title:"Shop",state:"finished",yours:true}]}};
		answers["/api/places/work?what=text"] = {status:"done",text:"Old",revision:"one"};
		const writeBox = (box, text) => { box.value = text; box.oninput?.(); };
		const edit = () => { press(slot,"Send it back"); press(slot,"Edit the plan as text"); };
		show(places); edit()`)
	b.run(`writeBox(slot.querySelector("textarea"), "More");
		writeBox(slot.querySelector(".ct-text textarea"), "New plan");
		writeBox(slot.querySelector(".ct-note textarea"), "Fix it");` + reopenSection + `; edit()`)
	b.says(`JSON.stringify(slot.querySelectorAll("textarea").map(x=>x.value))`, "More", "New plan", "Fix it")
}

const memoryPage = `const places = {memory:{ready:true,version:1,can:{edit:true,propose:true,delete:true}}};
 answers["/api/places/memory"] = {entries:[{id:"m",title:"Tabs",body:"Use tabs",kind:"fact",changed:"2026-01-01T09:00:00Z"}]};
 show(places)`

func TestMemoryDrafts(t *testing.T) {
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	b.run(memoryPage)
	b.run(`const change = text => {const box=slot.querySelector(".me-edit textarea"); box.value=text; box.oninput()};
 press(slot,"Open Tabs"); press(slot,"Edit"); change("Spaces");` + reopenSection)
	b.run(`press(slot,"Add a memory"); change("A fact");` + reopenSection)
	b.run(`press(slot,"Open Tabs"); press(slot,"Edit")`)
	b.says(`slot.querySelector(".me-edit textarea").value`, "Spaces")
	b.run(`press(slot,"Leave it as it was"); press(slot,"Add a memory")`)
	b.says(`slot.querySelector(".me-edit textarea").value`, "A fact")
}

func TestMapDrafts(t *testing.T) {
	b := mountMap(t, fields{"layouts": fields{"architecture": fields{"nodes": []any{fields{"id": "shop", "x": 0, "y": 0, "width": 150, "height": 60}}, "edges": []any{}, "width": 600, "height": 200}}, "groups": fields{}, "connections": fields{}, "revision": 2, "digest": "two", "accepted": true, "parts": fields{"shop": fields{"name": "Shop"}}}, fields{})
	b.run(`const draw=()=>show({ready:true,state:"map",can:{create:true,talk:true,point:true}}),
 part=()=>slot.querySelector(".ca-node").onclick(),
 change=(box,text)=>{box.value=text; box.oninput()}; draw()`)
	b.run(`part(); change(slot.querySelector(".ca-beside textarea"),"Why?"); press(slot,"Change the map"); change(slot.querySelector("textarea"),"A new road");
 map.dispose(); slot.replaceChildren(); map=adapter.mountConsoleArchitecture(slot,component,outside); draw()`)
	b.run(`press(slot,"Change the map")`)
	b.says(`slot.querySelector("textarea").value`, "A new road")
	b.run(`press(slot,"Change the map"); if(!slot.querySelector(".ca-beside textarea")) part()`)
	b.says(`slot.querySelector(".ca-beside textarea").value`, "Why?")
}

func TestRevokedPage(t *testing.T) {
	_, p := openWith(t, newOutside().needs())
	b, draw := drawn(t, p)
	draw()
	b.run(`let again="saved";
 localStorage.getItem=k=>k.includes("again")?again:null;
 localStorage.removeItem=k=>{if(k.includes("again"))again=""};
 globalThis.fetch=async()=>({ok:false,status:401,headers:{get:k=>k==="X-Marshal-Board-Link-Reused"?"1":""},text:async()=>"",json:async()=>({})});
 deliver({done:true})`)
	b.run("timers()")
	b.run("timers()")
	b.says(`document.querySelector("#offline").textContent`, "This link was used before", "Open in browser")
	b.says(`[!again,document.querySelector("#console-again").hidden].join()`, "true,true")
}

func TestForgetReason(t *testing.T) {
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	b.run(memoryPage)
	b.run(`press(slot,"Open Tabs"); press(slot,"Forget it");
 const why=slot.querySelector(".me-why input"); why.value="Too old"; why.oninput?.();
 view.now+=60000; show(places); places.memory.version++; show(places)`)
	b.run(`press(slot,"Yes, forget it")`)
	b.last(`"why":"Too old"`)
}

func TestBranchWords(t *testing.T) {
	b := newBrowser(t)
	b.module("tree", "console-tree.js")
	b.run(`const slot=document.createElement("div"); document.body.append(slot);
 const mount=()=>tree.mountTree(slot,true,async()=>({status:"done"}));
 const field=()=>slot.querySelector("input");
 let card=mount(); const draw=(Version,folder="shop")=>card.update({Version,Offer:{},CanGrow:true},folder);
 draw(1); field().focus(); field().value="Add orders"; field().oninput?.(); draw(2)`)
	b.says(`[field().value,document.activeElement===field()].join()`, "Add orders,true")
	b.run(`slot.replaceChildren(); card=mount(); draw(3,"elsewhere")`)
	if got := b.says("field().value"); got != "" {
		t.Error(got)
	}
	b.run(`draw(3)`)
	b.says("field().value", "Add orders")
}
