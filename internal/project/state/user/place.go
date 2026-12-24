package usernode

import "path/filepath"

// Records is the folder of the user's own records below the folder where
// Marshal keeps everything. It lies beside the projects, in none of them.
func Records(kept string) string { return filepath.Join(kept, "user", "records") }
