package architecture

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
)

// AcceptedBreak records what the user accepted when this revision was current.
// It is history, never permission for a later change.
type AcceptedBreak struct {
	Revision int
	TreeFinding
}

func (b AcceptedBreak) String() string {
	return fmt.Sprintf("Accepted at map revision %d — %s", b.Revision, b.TreeFinding.String())
}

// RecordAccepted saves only the new breaks shown for the result the user accepted.
// Call after the merge and FollowTree, with the updated map's revision and digest.
func (p *Project) RecordAccepted(revision int, digest string, shown []TreeFinding) error {
	p.following.Lock()
	defer p.following.Unlock()
	m, err := p.Map()
	if err != nil {
		return err
	}
	if m.Revision != revision || m.Digest != digest {
		return ErrMapChanged
	}
	all := m.AcceptedBreaks
	for _, f := range shown {
		if f.Existing || f.Unknown {
			continue
		}
		b := AcceptedBreak{revision, f}
		if !slices.Contains(all, b) {
			all = append(all, b)
		}
	}
	if len(all) == len(m.AcceptedBreaks) {
		return nil
	}
	return store(p.treeFile("accepted.json"), all)
}

func (p *Project) withAccepted(m Map) (Map, error) {
	var all []AcceptedBreak
	if err := load(p.treeFile("accepted.json"), &all); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Map{}, err
	}
	for _, b := range all {
		if b.Revision <= m.Revision {
			m.AcceptedBreaks = append(m.AcceptedBreaks, b)
		}
	}
	return m, nil
}
