package tui

import (
	"context"
	"strings"
)

// lineFileMatches are the project files for a word after "@" in the Console's
// message line while no conversation is open, whose own box has a list of its
// own. The host searches; its answer opens the list again.
func (w *Workspace) lineFileMatches(word string) []string {
	s := &w.lineFiles
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.HasPrefix(word, "@") || w.mountedConsole() == nil {
		s.closeLocked()
		return nil
	}
	name := []rune(word)
	find, _, _ := composerFileName(name, 1, len(name))
	if s.menu != menuFiles || s.word != find {
		s.closeLocked()
		s.menu, s.word, s.pending = menuFiles, find, true
		search := s.search
		w.startBackground(w.workers.context(), func(ctx context.Context) {
			w.searchFiles(ctx, &s.mu, s, search, find)
			w.postUI(ctx, func() {
				w.refreshCompletion()
				w.requestRepaint()
			})
		})
		return nil
	}
	var files []string
	for _, row := range s.rows {
		files = append(files, row.insert)
	}
	return files
}
