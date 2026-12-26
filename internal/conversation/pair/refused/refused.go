package refused

import (
	"slices"
	"strings"
)

// Steps follows the steps of one reply. No request names its step, so it is taken for the
// step that began last, or for the next one when none is open. The zero value is ready.
type Steps struct {
	open   []string // those that have begun and not ended, in their order
	no     map[string]bool
	coming int // requests that were refused before their step was told

	changing map[string]bool // whether an open step is to change files
	asked    map[string]bool // whether the user decides about it
	early    int             // questions to the user that came before their step was told
}

// Asks notes that the engine asked the user, whose answer counts then: when the step fails
// after it, its mode did not refuse it.
func (s *Steps) Asks() {
	for _, step := range slices.Backward(s.open) {
		if !s.asked[step] {
			s.decides(step)
			return
		}
	}
	s.early++
}

func (s *Steps) decides(step string) {
	if s.asked == nil {
		s.asked = map[string]bool{}
	}
	s.asked[step] = true
}

// No notes that the engine asked for something and was told no.
func (s *Steps) No() {
	for _, step := range slices.Backward(s.open) {
		if !s.no[step] {
			s.note(step)
			return
		}
	}
	s.coming++
}

// Said notes that the engine went on with its text: what fails later has another reason.
func (s *Steps) Said() { s.coming, s.early = 0, 0 }

// Told takes the news of one step and reports whether it ended because of a no. title is
// empty where it is the one told before, and why is the engine's reason for a failure. A
// step that was to change files and failed for a reason counts as refused also when nobody
// was asked: the second is in the mode in which it only reads, and the engine does not tell
// that no apart from a failure. Without a reason it was only cut off with the reply.
func (s *Steps) Told(step, title, why string, ended, failed bool) (declined bool) {
	if title != "" {
		if s.changing == nil {
			s.changing = map[string]bool{}
		}
		s.changing[step] = changes(title)
	}
	at := slices.Index(s.open, step)
	if at < 0 && s.coming > 0 && (!ended || failed) {
		s.coming--
		s.note(step)
	}
	if at < 0 && s.early > 0 {
		s.early--
		s.decides(step)
	}
	if !ended {
		if at < 0 {
			s.open = append(s.open, step)
		}
		return false
	}
	if at >= 0 {
		s.open = slices.Delete(s.open, at, at+1)
	}
	declined = failed && (s.no[step] || why != "" && s.changing[step] && !s.asked[step])
	delete(s.no, step)
	delete(s.changing, step)
	delete(s.asked, step)
	return declined
}

func (s *Steps) note(step string) {
	if s.no == nil {
		s.no = map[string]bool{}
	}
	s.no[step] = true
}

// changes reports whether a title is that of a step that changes files. The engines title it
// "Change" and the files, or with the tool's name alone while the files are not known.
func changes(title string) bool {
	verb, files, _ := strings.Cut(title, " ")
	switch verb {
	case "Change", "Delete", "Move":
		return files != ""
	case "Edit", "Write":
		return files == ""
	}
	return false
}
