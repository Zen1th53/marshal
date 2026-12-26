package security

// Entry is what the frame says of a section that cannot be opened yet.
type Entry struct {
	Locked bool   `json:"locked"`
	Says   string `json:"says"`
}

// Frame is the part of the page's frame that belongs to Security.
func Frame() Entry { return Entry{Locked: true, Says: "Security is coming soon."} }
