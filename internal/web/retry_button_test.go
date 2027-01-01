package web_test

import "testing"

func TestRetryButtonIdentifiesTheStoppedJob(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.work = {ready:true, loaded:true, version:1, can:{build:true}, functions:[{id:"build",ready:true}], tasks:[], own:[], runs:[],
 jobs:[{id:"job-1",kind:"build",title:"Dig a pond",state:"stopped",retry:"build",order:"Dig a pond",task:""}]};
 show({work}); press(slot,"Try again")`)
	b.last(`"previous":"job-1"`, `"text":"Dig a pond"`)
	b.run(`show({work:{...work,version:2,jobs:[],tasks:[{id:"place:pond",title:"You stopped this order, so nothing was started.",do:"Dig a pond"}]}}); timers(); press(slot,"Try again")`)
	b.last(`"id":"place:pond"`)
}

func TestPlaceOrderOutsidePlan(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.work={ready:true,loaded:true,version:1,can:{build:true,remove:true,arrange:true,words:true,change:true,reviewplan:true},goal:{},functions:[{id:"build",ready:true}],jobs:[],tasks:[{id:"place:pond",title:"Marshal was closed before the place was chosen.",do:"Dig a pond\nKeep the path."}]}; show({work})`)
	b.says("slot.textContent", "Marshal was closed before the place was chosen.", "Dig a pond", "Keep the path.", "Try again", "Remove")
	b.run(`if(slot.textContent.includes("Files and order")||slot.textContent.includes("review the plan")||slot.textContent.includes("place:pond"))throw Error(slot.textContent);
	press(slot,"Remove")`)
	b.last(`"remove"`, `"id":"place:pond"`)
	b.run(`show({work:{...work,version:2,tasks:[...work.tasks,{id:"path",title:"Path",do:"Make a path"}]}});press(slot,"Files and order");
	if(slot.textContent.split("Marshal was closed").length!==2)throw Error(slot.textContent)`)
}

func TestPlaceOrderStillOfferedAfterOtherJobs(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`show({work:{ready:true,loaded:true,version:1,can:{build:true},functions:[{id:"build",ready:true}],jobs:[
	...[1,2,3].map(id=>({id:"job-"+id,kind:"plan",title:"Plan",state:"done"})),
	{id:"pond",kind:"build",title:"Dig a pond",retry:"build",order:"Dig a pond",state:"left",failure:"You left this order for later, so nothing was started."}]}})`)
	b.says("slot.textContent", "Dig a pond", "You left this order for later, so nothing was started.", "Order it again")
	b.run(`press(slot,"Order it again")`)
	b.last(`"previous":"pond"`)
}

func TestPlaceOrderRetryShowsQuestionFromFilteredList(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.other = {id:"path",kind:"build",title:"Make a path",state:"stopped",retry:"build",order:"Make a path"};
	globalThis.work = {ready:true,loaded:true,can:{build:true},goal:{},jobs:[
	  {id:"pond",kind:"build",title:"Dig a pond",state:"stopped",retry:"build",order:"Dig a pond"},other]};
	show({work}); press(slot,"Ended last2"); timers(); press(slot,"Try again")`)
	b.last(`"previous":"pond"`)
	b.run(`show({work:{...work,jobs:[{id:"new",kind:"build",title:"Dig a pond",state:"running",
	  question:{id:"ask",text:"Grow the branch pond?",choices:[{id:"yes",label:"Grow"}]}},other]}}); timers(); if(slot.textContent.split("Dig a pond").length!==2)throw Error(slot.textContent)`)
	b.says("slot.textContent", "Grow the branch pond?")
}
