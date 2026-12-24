package refused

import "slices"

// Steps follows the steps of one reply. No request names its step, so it is taken for the
// step that began last, or for the next one when none is open. The zero value is ready.
type Steps struct {
	open   []string // those that have begun and not ended, in their order
	no     map[string]bool
	coming int // requests that were refused before their step was told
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
func (s *Steps) Said() { s.coming = 0 }

// Told takes the news of one step and reports whether it ended because of a no.
func (s *Steps) Told(step string, ended, failed bool) (declined bool) {
	at := slices.Index(s.open, step)
	if at < 0 && s.coming > 0 && (!ended || failed) {
		s.coming--
		s.note(step)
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
	declined = failed && s.no[step]
	delete(s.no, step)
	return declined
}

func (s *Steps) note(step string) {
	if s.no == nil {
		s.no = map[string]bool{}
	}
	s.no[step] = true
}
