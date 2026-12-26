package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Check is one thing that is looked at on the first start.
type Check struct {
	Name     string
	Ready    bool
	Sentence string  // what is missing; empty when Ready
	Label    string  // the text of the one button, or ""
	Web      string  // the address the button opens, or ""
	Step     string  // the step the button starts, or ""
	Ways     []Check // see Engines
	CanWait  bool    // the first message can go ahead without it
}

// ChooseFolder is the step "let the user choose another project folder".
const ChooseFolder = "choose-folder"

// GitName is the step "ask the user for the name and the email that Git puts on commits".
const GitName = "git-name"

// Git looks for git. It starts nothing.
func Git() Check {
	c := Check{Name: "Git", Ready: findGit()}
	if !c.Ready {
		c.Sentence = "Git is not installed, and Marshal needs it to keep track of changes."
		c.Label, c.Web = "Get Git", "https://git-scm.com/downloads"
	}
	return c
}

func findGit() bool {
	file, err := exec.LookPath("git")
	if err != nil {
		return false
	}
	if runtime.GOOS != "darwin" || file != "/usr/bin/git" {
		return true
	}
	// macOS always has a /usr/bin/git. It works only when the developer tools
	// that it hands over to are installed.
	for _, tools := range []string{
		"/var/db/xcode_select_link",
		"/Library/Developer/CommandLineTools",
		"/Applications/Xcode.app/Contents/Developer",
	} {
		if _, err := os.Stat(filepath.Join(tools, "usr/bin/git")); err == nil {
			return true
		}
	}
	return false
}

// Folder looks whether files can be written in the project folder. Only trying
// it tells the truth on every system. Git ignores empty directories.
func Folder(folder string) Check {
	c := Check{Name: "Project folder"}
	if folder != "" {
		if dir, err := trialFolder(folder); err == nil && os.Remove(dir) == nil {
			c.Ready = true
			return c
		}
	}
	c.Sentence = "Marshal cannot write files in this folder."
	c.Label, c.Step = "Choose another folder", ChooseFolder
	return c
}

func trialFolder(folder string) (string, error) {
	return os.MkdirTemp(folder, ".marshal-check-*")
}
