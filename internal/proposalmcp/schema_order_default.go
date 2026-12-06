//go:build governed

package proposalmcp

// orderActionKeys: the governed edition keeps every part of an order
// required, as app.ManualOrder.Validate does there.
var orderActionKeys = []string{"title", "instructions", "acceptance", "files", "check"}
