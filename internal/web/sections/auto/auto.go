package auto

// Entry is what the frame says of a way of working that cannot be chosen yet.
type Entry struct {
	Locked bool   `json:"locked"`
	Name   string `json:"name"`
	Does   string `json:"does"`
	Says   string `json:"says"`
}

// Frame is the part of the page's frame that belongs to Marshal's own Auto. It
// has nothing to do with an auto mode that an engine has among its permissions.
func Frame() Entry {
	return Entry{Locked: true, Name: "Marshal's Auto", Does: "Marshal does the whole work by itself.", Says: "Marshal's Auto is coming soon."}
}
