//go:build !governed

package acpadapter

// NotUsed is the line for the screen when the adapter of a provider cannot be
// used. Nothing takes its place here.
func NotUsed(name, why string) string {
	return name + " did not start: " + why + "."
}

const (
	afterSetup = " Put that right and try again."
	afterPause = "Marshal does not start it by itself for an hour. Try again on the card starts it now."
)
