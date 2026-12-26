package web_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// Another folder is chosen with presses only, and not while a reply runs.
func TestChooseAFolder(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	opened, named := make(chan string, 1), make(chan string, 1)
	needs.Install = web.InstallNeeds{
		FirstUse: func(context.Context) []web.Check {
			return []web.Check{{Name: "A project folder", Sentence: "This is your home folder.", Button: web.InstallButton{Label: "Choose a folder", Step: web.StepFolder}},
				{Name: "Your name in Git", Sentence: "Git does not know you.", Button: web.InstallButton{Label: "Set your name", Step: web.StepIdentity}}}
		},
		Folders: func() ([]web.Folder, error) { return []web.Folder{{Path: "/w/shop", Name: "shop"}}, nil },
		FoldersIn: func(folder string) (web.FoldersInside, error) {
			if folder == "" {
				return web.FoldersInside{Folder: web.Folder{Path: "/w", Name: "w"}, Folders: []web.Folder{{Path: "/w/new", Name: "new"}}}, nil
			}
			return web.FoldersInside{Folder: web.Folder{Path: folder, Name: "new"}, Up: "/w"}, nil
		},
		OpenFolder: func(_ context.Context, folder string) (string, error) {
			opened <- folder
			return "It opens in a new window.", nil
		},
		SaveIdentity: func(_ context.Context, name, email string) error {
			if email == "bad" {
				return errors.New("This is not an email address.")
			}
			named <- name + " " + email
			return nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.install.can.folder", true)
	p.says(p.do("install", "folder", fields{"id": "/w/new"}), "refused", "in the list")
	p.says(p.json("GET", "/api/places/install?what=inside&folder=/etc", nil), "refused", "in the list")
	if d := p.json("GET", "/api/places/install?what=folders", nil); at(d, "folders.0.name") != "shop" {
		t.Errorf("the folders are %v", d)
	}
	if d := p.json("GET", "/api/places/install?what=inside&folder=", nil); at(d, "inside.folders.0.name") != "new" {
		t.Errorf("inside is %v", d)
	}
	p.tell(map[string]any{"action": "send", "text": "wait"})
	p.until("the reply", func(f frame) bool { return f.Conversation.Facts.Turn != nil })
	p.says(p.do("install", "folder", fields{"id": "/w/new"}), "refused", "still runs")
	p.tell(map[string]any{"action": "stop"})
	p.waitFor("the end of the reply", func() bool { return p.do("install", "folder", fields{"id": "/w/new"})["status"] == "done" })
	if got := <-opened; got != "/w/new" {
		t.Errorf("opened %s", got)
	}
	p.shows("places.install.then", "It opens in a new window.")
	p.says(p.do("install", "identity", fields{"name": "Ann", "email": " "}), "refused", "both")
	p.says(p.do("install", "identity", fields{"name": "Ann", "email": "bad"}), "refused", "not an email")
	p.says(p.do("install", "identity", fields{"name": " Ann ", "email": "ann@example.org"}), "done")
	if got := <-named; got != "Ann ann@example.org" {
		t.Errorf("Git got %s", got)
	}
}

func TestFolderButtons(t *testing.T) {
	b := newBrowser(t)
	b.section("report", "console-report.js")
	b.run(`answers = {"/api/places/install?what=folders": {status: "done", folders: [{path: "/w/shop", name: "shop"}]},
	    "/api/places/install?what=inside&folder=%2Fw%2Fnew": {status: "done", inside: {folder: {path: "/w/new", name: "new"}, up: "/w", folders: []}},
	    "/api/places/install?what=inside": {status: "done", inside: {folder: {path: "/w", name: "w"}, up: "", folders: [{path: "/w/new", name: "new"}]}}};
	  globalThis.install = {version: "1", checked: true, checking: false, can: {folder: true, browse: true, identity: true}, then: "",
	    checks: [{name: "Folder", ready: false, sentence: "Home.", button: {label: "Choose a folder", step: "choose-folder"}}, {name: "Git", ready: false, sentence: "Who?", button: {label: "Set your name", step: "git-identity"}}]};
	  globalThis.over = document.createElement("div"); document.body.append(over);
	  globalThis.first = made.mountFirst(over, board); first.update(install, false); press(over, "Choose a folder")`)
	b.says(`over.textContent`, "shop", "/w/shop")
	b.run(`press(over, "Look through the folders of this computer")`)
	b.run(`first.update({...install, checking: true}, false); press(over, "Look into new")`) // what is open stays open
	b.says(`over.textContent`, "There are no folders in it.", "One folder up")
	b.run(`press(over, "Work in new")`)
	b.last(`"install","folder",{"id":"/w/new"}`)
	b.run(`first.update({...install, checks: [], then: "It opens in a new window."}, false)`)
	b.says(`over.textContent`, "It opens in a new window.")

	b.run(`first.update(install, false); press(over, "Set your name"); for (const [i, v] of ["Ann", "ann@example.org"].entries()) { const f = over.querySelectorAll("input")[i]; f.value = v; f.oninput(); } press(over, "Save name and email")`)
	b.last(`"identity"`, `"name":"Ann"`, `"email":"ann@example.org"`)

	// At any other time the page of this computer offers it.
	b.run(`page.update({places: {install: {...install, checks: []}}, folder: "/w/shop"}, view)`)
	b.says(`slot.textContent`, "The folder Marshal works in", "/w/shop")
	b.run(`press(slot, "Choose another folder")`)
	b.run(`press(slot, "Work in shop")`)
	b.last(`"folder",{"id":"/w/shop"}`)
	b.calm()
}

func TestGitFirstCommitCard(t *testing.T) {
	n := newOutside().needs()
	n.Work.Functions = func(context.Context) []web.Function {
		return []web.Function{{ID: "build", Prepare: &web.Preparable{Button: "Prepare folder", Does: "Commit the project files.", NeedsIdentity: true}}}
	}
	saved := make(chan string, 4)
	n.Work.PrepareAs = func(_ context.Context, name, email string) error {
		saved <- name + " " + email
		return nil
	}
	_, p := openWith(t, n)
	p.shows("places.work.functions.0.prepare.needsIdentity", true)
	p.says(p.do("work", "prepareAs", fields{"name": "Dev", "email": " "}), "refused", "both")
	p.says(p.do("work", "prepareAs", fields{"name": "Dev", "email": "dev@example.org", "id": "Prepare folder", "text": "Older description"}), "refused", "changed")
	b, _ := drawn(t, p)
	b.run(`document.querySelector('[data-section="tasks"]').click(); globalThis.git=document.querySelector("#console-section")`)
	b.says("git.textContent", "Commit the project files.", "this folder only", "Save here and make the first commit")
	b.run(`press(git,"Not now"); press(git,"Set up Git here");
	for (const [i, v] of [" Dev ", " dev@example.org "].entries()) {
	  const input=git.querySelectorAll(".cv-input")[i]; input.value=v; input.oninput();
	}
	press(git,"Save here and make the first commit")`)
	if len(saved) != 1 || <-saved != "Dev dev@example.org" {
		t.Fatal("expected one first commit with the displayed identity")
	}
	b.calm()
}
