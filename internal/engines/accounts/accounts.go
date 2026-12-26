package accounts

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Variable tells Codex in which folder its settings, its sign-in and its
// conversations are. An account is such a folder.
const Variable = "CODEX_HOME"

const most = 16

// Account is one account. ID says nothing about its owner and stays the same as long
// as the folder does.
type Account struct {
	ID, Name string // Name is for the screen, such as "~/.codex-2"
	Folder   string // absolute
	Usual    bool   // the one that Codex takes by itself
}

// List finds the accounts of Codex: the usual one first, then the other folders in
// the user's home that are named .codex or .codex-something and that Codex has used.
// It looks at names only and never opens a file: which account is signed in where,
// only Codex tells.
func List(env []string) (all []Account) {
	values := map[string]string{}
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
	}
	home, usual := values["HOME"], values[Variable]
	if usual == "" {
		if home == "" {
			return nil
		}
		usual = filepath.Join(home, ".codex")
	}
	seen := map[string]bool{}
	add := func(folder string, first bool) {
		real := folder
		if found, err := filepath.EvalSymlinks(folder); err == nil {
			real = found
		}
		if seen[real] || len(all) == most {
			return
		}
		seen[real] = true
		sum := sha256.Sum256([]byte(real))
		all = append(all, Account{ID: "codex-" + hex.EncodeToString(sum[:4]), Name: name(home, folder), Folder: folder, Usual: first})
	}
	add(usual, true)
	entries, _ := os.ReadDir(home) // sorted by name
	for _, e := range entries {
		folder := filepath.Join(home, e.Name())
		if (e.Name() == ".codex" || strings.HasPrefix(e.Name(), ".codex-")) && used(folder) {
			add(folder, false)
		}
	}
	return all
}

// used reports whether Codex has kept something in a folder.
func used(folder string) bool {
	return slices.ContainsFunc([]string{"config.toml", "auth.json", "sessions"}, func(name string) bool {
		_, err := os.Stat(filepath.Join(folder, name))
		return err == nil
	})
}

func name(home, folder string) string {
	if near, err := filepath.Rel(home, folder); home != "" && err == nil && filepath.IsLocal(near) {
		return Masked("~/" + filepath.ToSlash(near))
	}
	return Masked(filepath.Base(folder))
}

var address = regexp.MustCompile(`([\p{L}\p{N}._%+'-]+)@([\p{L}\p{N}-]+(?:\.[\p{L}\p{N}-]+)*)`)

// Masked hides the most of every e-mail address in a text: "someone@example.org"
// becomes "som…@example.org".
func Masked(text string) string {
	return address.ReplaceAllStringFunc(text, func(found string) string {
		local, domain, _ := strings.Cut(found, "@")
		// The name of a folder begins before the address.
		before := ""
		if rest, ok := strings.CutPrefix(local, ".codex-"); ok {
			before, local = ".codex-", rest
		}
		letters := []rune(local)
		keep := 3
		if len(letters) < 5 {
			keep = 1
		}
		return before + string(letters[:max(0, min(keep, len(letters)-1))]) + "…@" + domain
	})
}
