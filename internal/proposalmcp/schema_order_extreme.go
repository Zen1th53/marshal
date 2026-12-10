//go:build !governed

package proposalmcp

var editionManualChatStages = []string{"resume"}

// orderActionKeys: in the default edition an order may be plain language:
// only the instructions are required, and MARSHAL fills a missing title,
// acceptance, files and check (app.ManualOrder.WithDefaults). An order may
// name its worker: provider, model and effort.
var orderActionKeys = []string{"instructions", "title?", "acceptance?", "files?", "check?", "provider?", "model?", "effort?"}
