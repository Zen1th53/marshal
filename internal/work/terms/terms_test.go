package terms

import "testing"

func TestSettle(t *testing.T) {
	talk, start := Choice{"claude", "haiku", "low"}, Choice{"claude", "opus", "max"}
	same := func(engine string) Choice { // workers as the conversation; an older choice is still kept
		if engine == "claude" {
			return Choice{"claude", "opus", "high"}
		}
		return Choice{Engine: engine}
	}
	codex := func(string) Choice { return Choice{"codex", "big", "high"} }
	usual := func(string) Choice { return Choice{Engine: "claude"} }
	for name, c := range map[string]struct {
		ordered Choice
		from    From
		want    Choice
	}{
		"as the conversation":            {Choice{}, From{talk, same, start}, talk},
		"no worker":                      {Choice{}, From{talk, nil, start}, talk},
		"its default stays its default":  {Choice{}, From{Choice{Engine: "claude"}, same, start}, Choice{Engine: "claude"}},
		"its own engine by name":         {Choice{Engine: "claude"}, From{talk, same, start}, talk},
		"a model in the order":           {Choice{Model: "sonnet"}, From{talk, same, start}, Choice{"claude", "sonnet", ""}},
		"an effort in the order":         {Choice{Effort: "high"}, From{talk, same, start}, Choice{"claude", "haiku", "high"}},
		"the setting":                    {Choice{}, From{talk, codex, start}, Choice{"codex", "big", "high"}},
		"the setting's engine by name":   {Choice{Engine: "codex"}, From{talk, codex, start}, Choice{"codex", "big", "high"}},
		"the setting names no model":     {Choice{}, From{talk, usual, start}, talk},
		"another engine without a model": {Choice{}, From{Choice{Engine: "codex", Model: "big"}, usual, start}, Choice{Engine: "claude"}},
		"the order before the setting":   {Choice{Engine: "claude"}, From{talk, codex, start}, talk},
		"another engine":                 {Choice{Engine: "agy"}, From{talk, same, start}, Choice{Engine: "agy"}},
		"another one, as one begins":     {Choice{Engine: "codex"}, From{talk, nil, Choice{"codex", "big", ""}}, Choice{"codex", "big", ""}},
		"another one, from what is kept": {Choice{Engine: "claude"}, From{Choice{"codex", "big", ""}, same, start}, Choice{"claude", "opus", "high"}},
	} {
		if got := Settle(c.ordered, c.from); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
