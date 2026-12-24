//go:build governed

package acpadapter

// NotUsed is the line for the screen when the adapter of a provider cannot be
// used. This edition then has a connection of its own.
func NotUsed(name, why string) string {
	return name + " is running on Marshal's own connection: " + why + "."
}

const (
	afterSetup = " Once that is put right, the next conversation uses the adapter."
	afterPause = "Marshal uses its own connection for an hour."
)
