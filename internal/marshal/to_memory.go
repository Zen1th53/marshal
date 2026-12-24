package marshal

import (
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
)

// needsOfMemory is what the memory branch needs, answered by the project branch.
func needsOfMemory(opened *project.Project) memory.Needs {
	return memory.Needs{Store: memory.Store{
		Put: func(m memory.Record) error { return opened.Put(project.Record(m)) },
		Get: func(kind, key string) (memory.Record, bool, error) {
			p, found, err := opened.Get(kind, key)
			return memory.Record(p), found, err
		},
		List: func(kind string) ([]memory.Record, error) {
			all, err := opened.List(kind)
			return convert(all, func(p project.Record) memory.Record { return memory.Record(p) }), err
		},
		Delete: opened.Delete,
	}}
}
