package archconform

import (
	"reflect"
	"testing"
)

func TestSymbolAnchorsFollowMultilineDeclarations(t *testing.T) {
	for _, tc := range []struct {
		file, source string
		want         map[string]int
	}{
		{"App.vue", "<script lang=\"ts\">\n  export function save() {}\n</script>", map[string]int{"save": 2}},
		{"App.svelte", "<script lang=\"ts\">\n  export function save() {}\n</script>", map[string]int{"save": 2}},
		{"svc.ts", "export class Service {\n  run(\n    timeout: number,\n  ) {}\n}", map[string]int{"Service": 1, "Service.run": 2}},
		{"store.ts", "export class Store\n  implements Repo<{ id: string }>\n{\n  get() {}\n}", map[string]int{"Store": 1, "Store.get": 4}},
		{"reader.ts", "interface Reader<T extends {\n  id: string\n}>\n{\n  read(\n    source: T,\n  ): T\n}", map[string]int{"Reader": 1, "Reader.read": 5}},
		{"svc.py", "class Service:\n    items = [\n        1,\n]\n    def run(self):\n        pass", map[string]int{"Service": 1, "Service.run": 5}},
		{"worker.py", "class Worker:\n    text = \"\"\"line one\nline two\"\"\"\n    count = 1 + \\\n2\n    def run(self): pass", map[string]int{"Worker": 1, "Worker.run": 6}},
		{"continued.py", "class Worker:\n    def \\\n        run(self): pass\n\ntotal \\\n    = 1\n", map[string]int{"Worker": 1, "Worker.run": 2, "total": 5}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			got, known := Symbols(tc.file, tc.source)
			if !known || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("symbols = %v, want %v", got, tc.want)
			}
		})
	}
}
