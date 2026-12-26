package files

// Source identifies source paths in a complete project snapshot.
func Source(p string) bool { return isSource(p) }
