package motion

import (
	"embed"
	"io/fs"
)

//go:embed *.js
var files embed.FS

// Files are the page files of this node.
func Files() fs.FS { return files }
