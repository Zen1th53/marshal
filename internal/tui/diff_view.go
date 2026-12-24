package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

// DiffFile represents changes to a single file in the diff.
type DiffFile struct {
	Scope     string
	Path      string
	Additions int
	Deletions int
	Hunks     []string
}

// DiffViewer provides interactive navigation over git diffs with syntax coloring.
type DiffViewer struct {
	rawTitle     string
	rawMode      bool
	theme        *Theme
	workDir      string
	active       bool
	files        []DiffFile
	currentFile  int
	currentHunk  int
	rawDiff      string
	knownSecrets []string
	scope        string
	truncated    bool
	// source and choices are what is shown and what s goes through; no source
	// is the working tree. switching is set while the next one is read.
	source    string
	choices   []app.DiffSource
	switching bool
}

// NewDiffViewer creates a new DiffViewer instance for workDir.
func NewDiffViewer(th *Theme, workDir string) *DiffViewer {
	if th == nil {
		th = NewTheme(ThemeDefault, true, true)
	}
	return &DiffViewer{
		theme:   th,
		workDir: workDir,
	}
}

// SetSecrets sets sensitive strings to be redacted in diff output.
func (dv *DiffViewer) SetSecrets(secrets []string) {
	dv.knownSecrets = secrets
}

// IsOpen returns true if the diff viewer is currently active.
func (dv *DiffViewer) IsOpen() bool {
	return dv.active
}

// Open loads the latest git diff from the working directory and opens the viewer.
func (dv *DiffViewer) Open() error {
	dv.rawMode = false
	dv.rawTitle = ""
	if err := dv.Refresh(); err != nil {
		dv.active = false
		return err
	}
	dv.active = true
	return nil
}

// OpenRaw opens a standalone raw diff without inventory sections.
func (dv *DiffViewer) OpenRaw(title, raw string) {
	dv.rawMode = true
	dv.rawTitle = title
	dv.scope = ""
	dv.truncated = false
	dv.LoadRawDiff(raw)
	dv.active = true
}

// Close closes the diff viewer.
func (dv *DiffViewer) Close() {
	dv.active = false
}

// Toggle toggles the diff viewer.
func (dv *DiffViewer) Toggle() error {
	if dv.active {
		dv.Close()
		return nil
	}
	return dv.Open()
}

// Refresh re-runs git diff to update files and hunks.
func (dv *DiffViewer) Refresh() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	inventory, err := app.LoadDiffInventory(ctx, dv.workDir, dv.scope)
	if err != nil {
		dv.active = false
		dv.files = nil
		dv.rawDiff = ""
		return err
	}
	dv.files = nil
	dv.currentFile = 0
	dv.currentHunk = 0
	dv.truncated = inventory.Truncated
	files := make([]DiffFile, 0, len(inventory.Entries))
	for _, entry := range inventory.Entries {
		file := DiffFile{Scope: entry.Scope, Path: entry.Path, Hunks: []string{entry.Preview}}
		if entry.Scope != "untracked" {
			dv.parseDiff(entry.Preview)
			if len(dv.files) == 1 {
				file = dv.files[0]
				file.Scope = entry.Scope
				file.Path = entry.Path
				if len(file.Hunks) == 0 {
					file.Hunks = []string{entry.Preview}
				}
			}
		}
		files = append(files, file)
	}
	dv.files = files
	dv.currentFile = 0
	dv.currentHunk = 0

	return nil
}

// LoadRawDiff parses a raw diff string directly (useful for checkpoints or testing).
func (dv *DiffViewer) LoadRawDiff(raw string) {
	dv.rawDiff = raw
	dv.parseDiff(raw)
}

func (dv *DiffViewer) parseDiff(raw string) {
	dv.files = nil
	dv.currentFile = 0
	dv.currentHunk = 0

	if strings.TrimSpace(raw) == "" {
		return
	}

	lines := strings.Split(raw, "\n")
	var currentFile *DiffFile
	var currentHunkLines []string

	flushHunk := func() {
		if currentFile != nil && len(currentHunkLines) > 0 {
			currentFile.Hunks = append(currentFile.Hunks, strings.Join(currentHunkLines, "\n"))
			currentHunkLines = nil
		}
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git ") {
			flushHunk()
			parts := strings.Fields(line)
			path := ""
			if len(parts) >= 4 {
				path = strings.TrimPrefix(parts[3], "b/")
			}
			dv.files = append(dv.files, DiffFile{Path: path})
			currentFile = &dv.files[len(dv.files)-1]
		} else if currentFile == nil && strings.HasPrefix(line, "+++ ") {
			// A patch without Git's own header line.
			dv.files = append(dv.files, DiffFile{Path: strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")})
			currentFile = &dv.files[len(dv.files)-1]
		} else if strings.HasPrefix(line, "@@") {
			flushHunk()
			currentHunkLines = append(currentHunkLines, line)
		} else if currentFile != nil {
			if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
				currentFile.Additions++
				currentHunkLines = append(currentHunkLines, line)
			} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
				currentFile.Deletions++
				currentHunkLines = append(currentHunkLines, line)
			} else if len(currentHunkLines) > 0 {
				currentHunkLines = append(currentHunkLines, line)
			}
		}
	}
	flushHunk()
}

// HandleKey processes keyboard input when the diff viewer is active.
func (dv *DiffViewer) HandleKey(k KeyEvent) bool {
	if !dv.active {
		return false
	}

	switch k.Type {
	case KeyEsc, KeyF11:
		dv.Close()
		return true

	case KeyRune:
		switch k.Rune {
		case 'q', 'd':
			dv.Close()
			return true
		case 'n':
			dv.nextHunk()
			return true
		case 'p':
			dv.prevHunk()
			return true
		case 'j':
			dv.nextFile()
			return true
		case 'k':
			dv.prevFile()
			return true
		}

	case KeyDown:
		dv.nextHunk()
		return true

	case KeyUp:
		dv.prevHunk()
		return true

	case KeyRight:
		dv.nextFile()
		return true

	case KeyLeft:
		dv.prevFile()
		return true
	}

	return false
}

func (dv *DiffViewer) nextFile() {
	if len(dv.files) > 0 {
		dv.currentFile = (dv.currentFile + 1) % len(dv.files)
		dv.currentHunk = 0
	}
}

func (dv *DiffViewer) prevFile() {
	if len(dv.files) > 0 {
		dv.currentFile--
		if dv.currentFile < 0 {
			dv.currentFile = len(dv.files) - 1
		}
		dv.currentHunk = 0
	}
}

func (dv *DiffViewer) nextHunk() {
	if len(dv.files) == 0 {
		return
	}
	file := dv.files[dv.currentFile]
	if dv.currentHunk < len(file.Hunks)-1 {
		dv.currentHunk++
	} else if dv.currentFile < len(dv.files)-1 {
		dv.currentFile++
		dv.currentHunk = 0
	}
}

func (dv *DiffViewer) prevHunk() {
	if len(dv.files) == 0 {
		return
	}
	if dv.currentHunk > 0 {
		dv.currentHunk--
	} else if dv.currentFile > 0 {
		dv.currentFile--
		dv.currentHunk = len(dv.files[dv.currentFile].Hunks) - 1
		if dv.currentHunk < 0 {
			dv.currentHunk = 0
		}
	}
}

// Render returns styled lines for rendering the diff viewer modal in the terminal.
func (dv *DiffViewer) Render(width, height int) []string {
	if !dv.active {
		return nil
	}

	boxWidth := width - 4
	if boxWidth < 40 {
		boxWidth = 40
	}

	var lines []string

	// Header: ╭─ Git Diff (File X of Y) ─────────────────────────╮
	fileCount := len(dv.files)
	title := " Git Diff "
	if dv.scope != "" {
		title += "(" + dv.scope + ") "
	}
	if fileCount > 0 {
		title = fmt.Sprintf(" Git Diff [%d/%d files] ", dv.currentFile+1, fileCount)
	}
	if dv.truncated {
		title += "[inventory truncated] "
	}
	if dv.rawMode {
		title = " " + dv.rawTitle + " "
	}
	remWidth := boxWidth - VisibleLen(title) - 2
	if remWidth < 0 {
		remWidth = 0
	}
	header := fmt.Sprintf("%s%s%s%s%s",
		dv.theme.BoxTopLeft,
		dv.theme.BoxHoriz,
		dv.theme.Colorize(dv.theme.Marshal, title),
		strings.Repeat(dv.theme.BoxHoriz, remWidth),
		dv.theme.BoxTopRight,
	)
	lines = append(lines, header)

	if !dv.rawMode {
		sections := "staged | unstaged | untracked"
		if dv.scope != "" {
			sections = dv.scope
		}
		lines = append(lines, dv.theme.BoxVert+" Sections: "+sections)
		for _, section := range []string{"staged", "unstaged", "untracked"} {
			if dv.scope != "" && dv.scope != section {
				continue
			}
			count := 0
			for _, file := range dv.files {
				if file.Scope == section {
					count++
				}
			}
			lines = append(lines, fmt.Sprintf("%s %s: %d files", dv.theme.BoxVert, section, count))
		}
	}
	if len(dv.files) == 0 {
		cleanMsg := "  Working tree is clean (no uncommitted changes)"
		if dv.rawMode {
			cleanMsg = "  No changes"
		} else if dv.scope != "" {
			cleanMsg = "  No changes in " + dv.scope + " scope"
		}
		lines = append(lines, fmt.Sprintf("%s %s%s",
			dv.theme.BoxVert,
			PadRight(cleanMsg, boxWidth-4),
			dv.theme.BoxVert,
		))
	} else {
		curr := dv.files[dv.currentFile]
		fileSummary := fmt.Sprintf("%s  %s  %s",
			dv.theme.Colorize(dv.theme.Bold, strings.TrimPrefix(curr.Scope+" — "+curr.Path, " — ")),
			dv.theme.Colorize(dv.theme.Success, fmt.Sprintf("+%d", curr.Additions)),
			dv.theme.Colorize(dv.theme.Danger, fmt.Sprintf("-%d", curr.Deletions)),
		)
		lines = append(lines, fmt.Sprintf("%s %s%s",
			dv.theme.BoxVert,
			PadRight(fileSummary, boxWidth-4),
			dv.theme.BoxVert,
		))

		// Separator
		lines = append(lines, fmt.Sprintf("%s%s%s",
			dv.theme.BoxTRight,
			strings.Repeat(dv.theme.BoxHoriz, boxWidth-2),
			dv.theme.BoxTLeft,
		))

		// Render active hunk lines
		if len(curr.Hunks) > 0 && dv.currentHunk < len(curr.Hunks) {
			hunkText := RedactContent(curr.Hunks[dv.currentHunk], dv.knownSecrets)
			hunkLines := strings.Split(hunkText, "\n")
			maxHunkLines := height - 11
			if maxHunkLines < 5 {
				maxHunkLines = 5
			}
			for idx, hl := range hunkLines {
				if idx >= maxHunkLines {
					truncNotice := dv.theme.Colorize(dv.theme.Muted, fmt.Sprintf("... (%d more lines) ...", len(hunkLines)-maxHunkLines))
					lines = append(lines, fmt.Sprintf("%s %s%s",
						dv.theme.BoxVert,
						PadRight(truncNotice, boxWidth-4),
						dv.theme.BoxVert,
					))
					break
				}

				var styledLine string
				if strings.HasPrefix(hl, "+") {
					styledLine = dv.theme.Colorize(dv.theme.Success, hl)
				} else if strings.HasPrefix(hl, "-") {
					styledLine = dv.theme.Colorize(dv.theme.Danger, hl)
				} else if strings.HasPrefix(hl, "@@") {
					styledLine = dv.theme.Colorize(dv.theme.Marshal, hl)
				} else {
					styledLine = hl
				}

				lines = append(lines, fmt.Sprintf("%s %s%s",
					dv.theme.BoxVert,
					PadRight(styledLine, boxWidth-4),
					dv.theme.BoxVert,
				))
			}
		}
	}

	// Footer: ╰─ [n/p] Next/Prev Hunk  [←/→] File  [Esc] Close ───╯
	footerText := " " + diffFoot + " "
	footerPad := boxWidth - VisibleLen(footerText) - 2
	if footerPad < 0 {
		footerPad = 0
	}
	footer := fmt.Sprintf("%s%s%s%s%s",
		dv.theme.BoxBottomLeft,
		dv.theme.BoxHoriz,
		dv.theme.Colorize(dv.theme.Muted, footerText),
		strings.Repeat(dv.theme.BoxHoriz, footerPad),
		dv.theme.BoxBottomRight,
	)
	lines = append(lines, footer)

	return lines
}

// diffFoot names the keys of the viewer.
const diffFoot = "[n/p] Hunk  [←/→] File  [s/S] Source  [Esc/q] Close"

// diffHits are the places of diffFoot in the finished frame. Of a pair of keys the
// second is its own place, and the word does what the first of "next" does.
func diffHits(lines []string) []boardHit {
	letter := func(r rune) KeyEvent { return KeyEvent{Type: KeyRune, Rune: r} }
	var words []clickWord
	for _, foot := range wordHits(lines, []clickWord{{text: diffFoot, id: "diff"}}) {
		for _, part := range []struct {
			text string
			key  KeyEvent
		}{
			{"[n", letter('n')}, {"/p]", letter('p')}, {" Hunk", letter('n')},
			{"[←", KeyEvent{Type: KeyLeft}}, {"/→]", KeyEvent{Type: KeyRight}}, {" File", KeyEvent{Type: KeyRight}},
			{"[s", letter('s')}, {"/S]", letter('S')}, {" Source", letter('s')},
			{"[Esc/q] Close", KeyEvent{Type: KeyEsc}},
		} {
			words = append(words, clickWord{text: part.text, id: "diff:" + part.text, key: part.key, free: true})
		}
		hits := wordHits([]string{diffFoot}, words)
		for i := range hits {
			hits[i].row, hits[i].x0, hits[i].x1 = foot.row, hits[i].x0+foot.x0, hits[i].x1+foot.x0
		}
		return hits
	}
	return nil
}
