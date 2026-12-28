package cards

import "testing"

const base = `{"address":"price","does":"Prices.","children":["discount","gift-wrap"],"imports":[]}`

func TestMerge(t *testing.T) {
	for name, c := range map[string]struct{ base, ours, theirs, want string }{
		"a new sentence and a new child": {base,
			`{"address":"price","does":"Prices.","children":["discount","gift-wrap","stamp"],"imports":[]}`,
			`{"address":"price","does":"Prices <and> shipping.","children":["discount","gift-wrap"],"imports":[]}`,
			"{\n  \"address\": \"price\",\n  \"does\": \"Prices <and> shipping.\",\n  \"children\": [\n    \"discount\",\n    \"gift-wrap\",\n    \"stamp\"\n  ],\n  \"imports\": []\n}\n"},
		"a child from each": {base,
			`{"address":"price","does":"Prices.","children":["discount","gift-wrap","stamp"],"imports":[]}`,
			`{"address":"price","does":"Prices.","children":["shipping","discount","gift-wrap"],"imports":["example.org/post"]}`,
			"{\n  \"address\": \"price\",\n  \"does\": \"Prices.\",\n  \"children\": [\n    \"discount\",\n    \"gift-wrap\",\n    \"stamp\",\n    \"shipping\"\n  ],\n  \"imports\": [\n    \"example.org/post\"\n  ]\n}\n"},
		"a child gone on one side": {base,
			`{"address":"price","does":"Prices.","children":["gift-wrap"],"imports":[]}`,
			`{"address":"price","does":"Prices and shipping.","children":["discount","gift-wrap","shipping"],"imports":[]}`,
			"{\n  \"address\": \"price\",\n  \"does\": \"Prices and shipping.\",\n  \"children\": [\n    \"gift-wrap\",\n    \"shipping\"\n  ],\n  \"imports\": []\n}\n"},
		"no list of packages": {`{"address":"a","does":"A.","children":[]}`, `{"address":"a","does":"A.","children":["b"]}`, `{"address":"a","does":"B.","children":["c"]}`,
			"{\n  \"address\": \"a\",\n  \"does\": \"B.\",\n  \"children\": [\n    \"b\",\n    \"c\"\n  ]\n}\n"},
		"the list of packages taken out": {base,
			`{"address":"price","does":"Prices.","children":["discount","gift-wrap","stamp"],"imports":[]}`,
			`{"address":"price","does":"Prices.","children":["discount","gift-wrap"]}`,
			"{\n  \"address\": \"price\",\n  \"does\": \"Prices.\",\n  \"children\": [\n    \"discount\",\n    \"gift-wrap\",\n    \"stamp\"\n  ]\n}\n"},
		"two new sentences": {base,
			`{"address":"price","does":"Prices and stamps.","children":["discount","gift-wrap"],"imports":[]}`,
			`{"address":"price","does":"Prices and shipping.","children":["discount","gift-wrap"],"imports":[]}`, ""},
		"a field that nobody knows": {base, base, `{"address":"price","does":"Prices.","children":[],"owner":"me"}`, ""},
		"no card":                   {base, base, `{"address":`, ""},
		"more than a card":          {base, base, base + `{}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got, ok := Merge(c.base, c.ours, c.theirs); got != c.want || ok != (c.want != "") {
				t.Errorf("%v\n%s", ok, got)
			}
		})
	}
}
