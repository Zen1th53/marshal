//go:build !governed

package doctor

// probeMacIsolation reports nothing: this edition works on a Mac.
func probeMacIsolation(string, func(Result)) {}
