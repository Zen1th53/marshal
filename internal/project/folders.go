package project

import (
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/project/folders"
)

// FoldersInside is what a folder of this computer has in it.
type FoldersInside struct {
	Folder  Folder
	Up      string // the path of the folder around it; "" at the top
	Folders []Folder
}

// Folder is a folder that Open can take.
type Folder struct {
	Path string // absolute
	Name string
}

// FoldersIn lists the folders in a folder by name, without hidden ones; "" is
// the user's home folder. It opens and remembers nothing. That a folder is gone
// or not allowed is one sentence for the user.
func (h *Head) FoldersIn(folder string) (FoldersInside, error) {
	found, err := folders.In(folder)
	if err != nil {
		return FoldersInside{}, err
	}
	in := FoldersInside{Folder: named(found.Folder), Up: found.Up}
	for _, path := range found.Folders {
		in.Folders = append(in.Folders, named(path))
	}
	return in, nil
}

func named(path string) Folder { return Folder{Path: path, Name: filepath.Base(path)} }
