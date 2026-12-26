package architecture

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/lookup"
)

// ToolsFor checks the destination and supplies the same selection to every
// lookup. A large area can exceed the command line limit, so pass its key.
func (p *Project) ToolsFor(ctx context.Context, program, folder, base string, ref Reference) (Launch, error) {
	if err := p.CheckPlace(ctx, ref, folder, base); err != nil {
		return Launch{}, err
	}
	l, err := p.ToolsIn(program, folder)
	if err != nil {
		return Launch{}, err
	}
	if len(l.Args) == 3 {
		l.Args = append(l.Args, p.keep)
	}
	data, err := json.Marshal(ref)
	if err != nil {
		return Launch{}, err
	}
	key := fingerprint(ref)
	if err := replace(filepath.Join(l.Args[2], "places", key), data); err != nil {
		return Launch{}, err
	}
	l.Args = append(l.Args, key)
	return l, nil
}

func (p *Project) bind(key string) error {
	if _, err := hex.DecodeString(key); len(key) != 64 || err != nil {
		return ErrPlaceChanged
	}
	data, err := os.ReadFile(filepath.Join(p.keep, "places", key))
	var ref Reference
	if err != nil || json.Unmarshal(data, &ref) != nil || fingerprint(ref) != key {
		return ErrPlaceChanged
	}
	p.bound = &ref
	return nil
}

// guard checks older reads. treeRead also handles references from free searches.
func (p *Project) guard(t lookup.Tool) lookup.Tool {
	if strings.HasPrefix(t.Name, "tree_") {
		return t
	}
	run := t.Run
	t.Run = func(ctx context.Context, c lookup.Call) (string, error) {
		if p.bound == nil {
			return run(ctx, c)
		}
		ref := *p.bound
		if err := p.CheckPlace(ctx, ref, p.folder, ref.Base); err != nil {
			return "", err
		}
		text, err := run(ctx, c)
		if err != nil {
			return "", err
		}
		if err := p.CheckPlace(ctx, ref, p.folder, ref.Base); err != nil {
			return "", err
		}
		return text, nil
	}
	return t
}
