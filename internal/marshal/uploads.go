package marshal

import (
	"bytes"
	"os"
	"path/filepath"
)

// uploads are the folder for the files that are attached on the page, and those files in it
// that something kept still names. The page removes all others. So nothing is judged by what
// a branch can read: a file stays when its name stands anywhere in the records of the
// conversations, also in a damaged one. The list is nil, which removes nothing, when not
// every record can be had, and while there are saved copies: one that is brought back names
// the files of its own time.
func (r *root) uploads() (folder string, named []string, err error) {
	if folder, err = r.opened.Place("uploads"); err != nil {
		return "", nil, err
	}
	if copies, unreadable, bad := r.opened.Copies(); bad != nil || unreadable > 0 || len(copies) > 0 {
		return folder, nil, nil
	}
	there, bad := filepath.Glob(filepath.Join(folder, "*", "*", "*"))
	if bad != nil {
		return folder, nil, nil
	}
	found := map[string]bool{}
	for _, kind := range []string{"conversation", "turn", "waiting", treeKind} {
		all, bad := r.opened.List(kind)
		if bad != nil {
			return folder, nil, nil
		}
		for _, one := range all {
			for _, file := range there {
				dir := filepath.Dir(file) // its last two names are plain letters in any record
				end := filepath.Base(filepath.Dir(dir)) + string(os.PathSeparator) + filepath.Base(dir) + string(os.PathSeparator)
				found[file] = found[file] || bytes.Contains(one.Bytes, []byte(end))
			}
		}
	}
	named = []string{}
	for _, file := range there {
		if found[file] {
			named = append(named, file)
		}
	}
	return folder, named, nil
}
