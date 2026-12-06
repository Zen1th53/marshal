//go:build !governed

package proposalmcp

// orderActionKeys: in the default edition an order may be plain language:
// only the instructions are required, and MARSHAL fills a missing title,
// acceptance, files and check (app.ManualOrder.WithDefaults).
var orderActionKeys = []string{"instructions", "title?", "acceptance?", "files?", "check?"}
