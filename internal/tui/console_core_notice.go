package tui

import "github.com/Zen1th53/marshal/internal/board/vm"

// coreCopyNotice renders a status warning separately from the active card.
func (v boardVisual) coreCopyNotice(status vm.ConsoleStatus, cols int) []string {
	if cols < 1 || status.CoreCopyNotice == "" {
		return nil
	}
	lines := wrapBoardDetail(status.CoreCopyNotice, cols)
	for i, line := range lines {
		lines[i] = v.fg("waiting", line)
	}
	return lines
}
