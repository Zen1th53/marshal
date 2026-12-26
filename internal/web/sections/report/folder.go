package report

import "errors"

// folders lists what was opened before.
func (p *Page) folders() any {
	var all []Folder
	if p.needs.Folders != nil {
		var err error
		if all, err = p.needs.Folders(); err != nil {
			return refused(err)
		}
	}
	p.offer(all...)
	return map[string]any{"status": "done", "folders": append([]Folder{}, all...)}
}

// inside lists the folders in one that was offered; "" is the first.
func (p *Page) inside(folder string) any {
	p.mu.Lock()
	known := folder == "" || p.offered[folder]
	p.mu.Unlock()
	if !known {
		return refused(errors.New("Choose one of the folders in the list."))
	}
	in, err := p.needs.FoldersIn(folder)
	if err != nil {
		return refused(err)
	}
	p.offer(append(in.Folders, in.Folder, Folder{Path: in.Up})...)
	in.Folders = append([]Folder{}, in.Folders...)
	return map[string]any{"status": "done", "inside": in}
}

func (p *Page) offer(all ...Folder) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range all {
		if f.Path != "" {
			p.offered[f.Path] = true
		}
	}
}

// openFolder goes to a folder that was offered here.
func (p *Page) openFolder(folder string) any {
	if p.busy() {
		return refused(errors.New("Something still runs here. Wait for its end or stop it, then choose the folder."))
	}
	p.mu.Lock()
	known, moving := p.offered[folder], p.moving
	p.moving = moving || known
	p.mu.Unlock()
	switch {
	case !known:
		return refused(errors.New("Choose one of the folders in the list."))
	case moving:
		return refused(errors.New("This is being done already."))
	}
	then, err := p.needs.OpenFolder(p.ctx, folder)
	p.mu.Lock()
	p.moving = false
	if err == nil {
		p.then = then
	}
	p.mu.Unlock()
	if err != nil {
		return refused(err)
	}
	p.check()
	p.changed()
	return map[string]any{"status": "done", "then": then}
}
